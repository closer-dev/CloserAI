package support

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"closerai/internal/kernel"
	"closerai/internal/platform/llm"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/pgvector/pgvector-go"
	"github.com/riverqueue/river"
)

func (s *Service) Status(ctx context.Context, c kernel.SupportChat, next kernel.ConversationStatus, note string) error {
	q := s.q(ctx)
	if next != kernel.StatusWaitingOperator {
		_, err := q.Exec(ctx, "DELETE FROM support_handoffs WHERE conversation_id=$1", c.ConversationID)
		return err
	}
	_, err := q.Exec(ctx, `INSERT INTO support_handoffs(conversation_id,due_at,question,note)
	SELECT $1,clock_timestamp()+make_interval(mins=>coalesce((SELECT remind_minutes FROM support_desk_settings WHERE bot_id=$2),10)),
	coalesce((SELECT left(text,900) FROM messages WHERE conversation_id=$1 AND sender='customer' AND left(text,1)<>'/' ORDER BY id DESC LIMIT 1),'Клиент запросил специалиста'),$3
	ON CONFLICT(conversation_id) DO NOTHING`, c.ConversationID, c.BotID, note)
	return err
}
func (s *Service) remind(ctx context.Context) error {
	return s.tx.Do(ctx, func(ctx context.Context) error {
		rows, err := s.q(ctx).Query(ctx, `SELECT c.bot_id,st.chat_id,h.conversation_id::text||'/'||extract(epoch from h.started_at)::text AS key,h.conversation_id
		FROM support_handoffs h JOIN conversations c ON c.id=h.conversation_id JOIN support_staff st ON st.bot_id=c.bot_id
		WHERE c.status='waiting_operator' AND h.due_at<=now()
		AND NOT EXISTS(SELECT FROM support_notices n WHERE n.topic='reminder' AND n.bot_id=c.bot_id AND n.chat_id=st.chat_id AND n.event_key=h.conversation_id::text||'/'||extract(epoch from h.started_at)::text)
		ORDER BY h.due_at LIMIT 100`)
		if err != nil {
			return err
		}
		type item struct {
			Bot  uuid.UUID
			Chat int64
			Key  string
			Conv uuid.UUID
		}
		items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[item])
		if err != nil {
			return err
		}
		for _, v := range items {
			if err := s.notify(ctx, v.Bot, v.Chat, "reminder", v.Key, "Клиент ждёт ответа. Откройте очередь специалистов, обращение #"+strings.ToUpper(v.Conv.String()[:8])+".", nil); err != nil {
				return err
			}
		}
		return nil
	})
}

var privateDetails = regexp.MustCompile(`(?i)[\pL\d._%+-]+@[\pL\d.-]+\.[\pL]{2,}|https?://\S+|@[a-z0-9_]{3,}|\+?\d[\d ()-]{5,}\d|[\pL_-]*\d{3,}[\pL\d_-]*`)

type gapJob struct {
	ID int64 `json:"id"`
}

func (gapJob) Kind() string { return "support.group_gap" }

type gapWorker struct {
	river.WorkerDefaults[gapJob]
	s *Service
}

func (s *Service) Gap(ctx context.Context, c kernel.SupportChat, msg int64, question, reason string) error {
	if reason != "no_relevant_context" {
		return nil
	}
	example := privateDetails.ReplaceAllString(question, "[…]")
	var id int64
	err := s.q(ctx).QueryRow(ctx, `INSERT INTO support_gaps(bot_id,message_id,example) VALUES($1,$2,left($3,400)) ON CONFLICT(message_id) DO NOTHING RETURNING id`, c.BotID, msg, example).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.queue.Enqueue(ctx, gapJob{id}, nil)
}
func (w *gapWorker) Work(ctx context.Context, job *river.Job[gapJob]) error {
	s := w.s
	var text string
	var bot uuid.UUID
	err := s.pool.QueryRow(ctx, "SELECT example,bot_id FROM support_gaps WHERE id=$1 AND topic_id IS NULL", job.Args.ID).Scan(&text, &bot)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	v, err := s.model.Embed(ctx, []string{text})
	if err != nil {
		return err
	}
	if len(v) != 1 {
		return fmt.Errorf("expected one gap embedding")
	}
	if err := llm.ValidateEmbedding(v[0]); err != nil {
		return err
	}
	vector := pgvector.NewVector(v[0])
	return s.tx.Do(ctx, func(ctx context.Context) error {
		q := s.q(ctx)
		var id uuid.UUID
		if err := q.QueryRow(ctx, "SELECT id FROM bots WHERE id=$1 FOR UPDATE", bot).Scan(&id); err != nil {
			return err
		}
		err := q.QueryRow(ctx, "SELECT id FROM support_gap_topics WHERE bot_id=$1 AND (lower(title)=lower($2) OR 1-(embedding <=> $3)>=0.84) ORDER BY embedding <=> $3 LIMIT 1", bot, text, vector).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			err = q.QueryRow(ctx, "INSERT INTO support_gap_topics(bot_id,title,embedding) VALUES($1,$2,$3) RETURNING id", bot, text, vector).Scan(&id)
		}
		if err != nil {
			return err
		}
		_, err = q.Exec(ctx, "UPDATE support_gaps SET topic_id=$2 WHERE id=$1 AND topic_id IS NULL", job.Args.ID, id)
		return err
	})
}
