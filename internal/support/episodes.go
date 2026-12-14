package support

import (
	"context"
	"errors"
	"strings"

	"closerai/internal/kernel"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func (s *Service) Episode(ctx context.Context, c kernel.SupportChat, e kernel.Episode) error {
	_, err := s.q(ctx).Exec(ctx, `INSERT INTO support_episodes(id,bot_id,question_id,answer_id,reason,series,unresolved,opened,answered,queued)
 SELECT $1,$2,m.id,$4,$5,$6,$7,m.created_at,clock_timestamp(),CASE WHEN $8 THEN clock_timestamp() END FROM messages m
 JOIN conversations c ON c.id=m.conversation_id JOIN customers u ON u.id=c.customer_id
 WHERE m.id=$3 AND c.id=$9 AND c.bot_id=$2 AND u.tg_user_id>0 ON CONFLICT(question_id) DO NOTHING`,
		e.ID, c.BotID, e.Question, e.Answer, e.Reason, e.Series, e.Unresolved, e.Queued, c.ConversationID)
	return err
}

func (s *Service) feedback(ctx context.Context, c kernel.SupportChat, cmd string, args []string) (kernel.SupportReply, error) {
	id, err := uuid.Parse(strings.Join(args, " "))
	if err != nil || len(args) != 1 {
		return say("Этот ответ недоступен."), nil
	}
	var ok bool
	err = s.q(ctx).QueryRow(ctx, `UPDATE support_episodes e SET confirmed=CASE WHEN $4 AND NOT unresolved AND queued IS NULL AND taken IS NULL THEN coalesce(confirmed,clock_timestamp()) ELSE confirmed END,
 queued=CASE WHEN NOT $4 AND $5 THEN coalesce(queued,clock_timestamp()) ELSE queued END
 FROM messages m WHERE e.id=$1 AND e.bot_id=$2 AND e.question_id=m.id AND m.conversation_id=$3 RETURNING confirmed IS NOT NULL`, id, c.BotID, c.ConversationID, cmd == "/helped", c.Status == kernel.StatusBot).Scan(&ok)
	if errors.Is(err, pgx.ErrNoRows) {
		return say("Этот ответ недоступен."), nil
	}
	if err != nil {
		return kernel.SupportReply{}, err
	}
	if cmd == "/helped" && ok {
		return say("Спасибо за отзыв!"), nil
	}
	if cmd == "/need_staff" && c.Status == kernel.StatusBot {
		return kernel.SupportReply{EpisodeID: id, Text: "Специалист увидит переписку. Статус доступен по /status.", Handoff: true}, nil
	}
	return say("Текущий статус обращения можно узнать по /status."), nil
}
