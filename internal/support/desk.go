package support

import (
	"context"
	"errors"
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
	if next == kernel.StatusOperator {
		// A customer may request help on an earlier answer. Attribute the wait
		// only to the actual handoff, never to an unrelated last message.
		if _, err := q.Exec(ctx, `UPDATE support_episodes e SET taken=coalesce(taken,clock_timestamp())
 FROM support_handoffs h WHERE h.conversation_id=$1 AND e.bot_id=$2 AND h.episode_id=e.id`, c.ConversationID, c.BotID); err != nil {
			return err
		}
	}
	if next != kernel.StatusWaitingOperator {
		_, err := q.Exec(ctx, "DELETE FROM support_handoffs WHERE conversation_id=$1", c.ConversationID)
		return err
	}
	_, err := q.Exec(ctx, `INSERT INTO support_handoffs(conversation_id,due_at,question,note,episode_id)
	SELECT $1,clock_timestamp()+make_interval(mins=>coalesce((SELECT remind_minutes FROM support_desk_settings WHERE bot_id=$2),10)),
	coalesce((SELECT left(m.text,900) FROM messages m JOIN support_episodes e ON m.id=e.question_id WHERE e.id=$4 AND m.conversation_id=$1 AND e.bot_id=$2),
 (SELECT left(text,900) FROM messages WHERE conversation_id=$1 AND sender='customer' AND left(text,1)<>'/' ORDER BY id DESC LIMIT 1),'Клиент запросил специалиста'),$3,nullif($4::uuid,'00000000-0000-0000-0000-000000000000')
	ON CONFLICT(conversation_id) DO NOTHING`, c.ConversationID, c.BotID, note, c.EpisodeID)
	return err
}
func (s *Service) remind(ctx context.Context) error {
	return s.tx.Do(ctx, func(ctx context.Context) error {
		rows, err := s.q(ctx).Query(ctx, `SELECT c.bot_id,st.chat_id,h.conversation_id::text||'/'||extract(epoch from h.started_at)::text AS key,h.conversation_id
		FROM support_handoffs h JOIN conversations c ON c.id=h.conversation_id JOIN support_staff st ON st.bot_id=c.bot_id JOIN users u ON u.id=st.user_id AND u.is_active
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

	var names []string
	if err := s.q(ctx).QueryRow(ctx, "SELECT ARRAY[first_name,last_name,username] FROM customers WHERE tenant_id=$1 AND id=$2", c.TenantID, c.CustomerID).Scan(&names); err != nil {
		return err
	}
	example := mask(question, names)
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
	// If local embeddings are down, exact questions still reach the report.
	var vector *pgvector.Vector
	v, embedErr := s.model.Embed(ctx, []string{text})
	if embedErr == nil && len(v) == 1 && llm.ValidateEmbedding(v[0]) == nil {
		value := pgvector.NewVector(v[0])
		vector = &value
	}
	return s.tx.Do(ctx, func(ctx context.Context) error {
		q := s.q(ctx)
		var id uuid.UUID
		if err := q.QueryRow(ctx, "SELECT id FROM bots WHERE id=$1 FOR UPDATE", bot).Scan(&id); err != nil {
			return err
		}
		err := q.QueryRow(ctx, "SELECT id FROM support_gap_topics WHERE bot_id=$1 AND (closer_lower(title)=closer_lower($2) OR 1-(embedding <=> $3::vector)>=0.70) ORDER BY (closer_lower(title)=closer_lower($2)) DESC, embedding <=> $3::vector LIMIT 1", bot, text, vector).Scan(&id)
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

// Owner digests contain aggregate topics only and are sent once per UTC day
// to an explicitly linked owner account.
func (s *Service) digest(ctx context.Context) error {
	return s.tx.Do(ctx, func(ctx context.Context) error {
		rows, err := s.q(ctx).Query(ctx, `WITH counts AS (
		  SELECT t.bot_id,t.id,t.title,count(*) AS n FROM support_gap_topics t JOIN support_gaps g ON g.topic_id=t.id
		  WHERE t.document_id IS NULL AND g.created_at>=now()-interval '7 days' GROUP BY t.id
		),ranked AS (SELECT *,row_number() OVER(PARTITION BY bot_id ORDER BY n DESC,id) AS rank FROM counts),
		report AS (SELECT bot_id,string_agg(left(title,160)||' — '||n::text,E'\n' ORDER BY rank) AS body FROM ranked WHERE rank<=5 GROUP BY bot_id)
		SELECT r.bot_id,staff.chat_id,r.body,(now() AT TIME ZONE 'UTC')::date::text
		FROM report r JOIN support_staff staff ON staff.bot_id=r.bot_id JOIN users u ON u.id=staff.user_id AND u.role='owner' AND u.is_active
		WHERE NOT EXISTS(SELECT FROM support_notices n WHERE n.topic='gap_digest' AND n.bot_id=r.bot_id AND n.chat_id=staff.chat_id AND n.event_key=(now() AT TIME ZONE 'UTC')::date::text) LIMIT 100`)
		if err != nil {
			return err
		}
		type report struct {
			Bot        uuid.UUID
			Chat       int64
			Body, Date string
		}
		items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[report])
		if err != nil {
			return err
		}
		for _, r := range items {
			if err := s.notify(ctx, r.Bot, r.Chat, "gap_digest", r.Date, "Вопросы без ответа за 7 дней\n"+r.Body+"\nУтвердите правило в отчёте по пробелам, чтобы бот мог отвечать на эту тему.", nil); err != nil {
				return err
			}
		}
		return nil
	})
}

var amountWithCurrency = regexp.MustCompile(`(?i)^[0-9]{1,6}(?:[ \x{00a0}][0-9]{3})?[ \x{00a0}]*(?:₽|руб(?:лей|ля|ль)?)$`)
var redactPattern = regexp.MustCompile(`(?i)[0-9]{1,6}(?:[ \x{00a0}][0-9]{3})?[ \x{00a0}]*(?:₽|руб(?:лей|ля|ль)?)|` + privateDetails.String())

func mask(question string, names []string) string {
	example := redactPattern.ReplaceAllStringFunc(question, func(v string) string {
		if amountWithCurrency.MatchString(v) {
			return v
		}
		return "[…]"
	})
	for _, name := range names {
		if len([]rune(strings.TrimSpace(name))) >= 3 {
			example = regexp.MustCompile("(?i)"+regexp.QuoteMeta(name)).ReplaceAllString(example, "[…]")
		}
	}
	return example
}
