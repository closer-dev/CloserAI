package postgres

import (
	"context"

	"github.com/google/uuid"

	"closerai/internal/conversation/domain"
	"closerai/internal/platform/db"
)

func (r *Repository) QueueQuestion(ctx context.Context, tenant, conversation uuid.UUID, id int64, quote string) error {
	_, err := db.Executor(ctx, r.pool).Exec(ctx, `INSERT INTO pending_replies(message_id,conversation_id,quoted_answer)
 SELECT m.id,c.id,left($4,512) FROM conversations c JOIN messages m ON m.conversation_id=c.id
 WHERE c.tenant_id=$1 AND c.id=$2 AND m.id=$3 AND m.sender='customer' ON CONFLICT DO NOTHING`, tenant, conversation, id, quote)
	return err
}

func (r *Repository) Pending(ctx context.Context, tenant, conversation uuid.UUID, limit int) ([]domain.Message, error) {
	rows, err := db.Executor(ctx, r.pool).Query(ctx, `SELECT m.id, m.text, COALESCE(m.tg_message_id,0), p.quoted_answer
 FROM pending_replies p JOIN messages m ON m.id=p.message_id JOIN conversations c ON c.id=p.conversation_id
 WHERE c.tenant_id=$1 AND c.id=$2 ORDER BY p.message_id LIMIT $3`, tenant, conversation, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []domain.Message
	for rows.Next() {
		m := domain.Message{ConversationID: conversation}
		if err := rows.Scan(&m.ID, &m.Text, &m.TgMessageID, &m.QuotedAnswer); err != nil {
			return nil, err
		}
		result = append(result, m)
	}
	return result, rows.Err()
}

// A nil selection clears the pending turn when a human takes ownership.
func (r *Repository) FinishQuestions(ctx context.Context, tenant, conversation uuid.UUID, ids []int64) error {
	_, err := db.Executor(ctx, r.pool).Exec(ctx, `DELETE FROM pending_replies p USING conversations c
 WHERE c.id=p.conversation_id AND c.tenant_id=$1 AND c.id=$2 AND ($3::bigint[] IS NULL OR p.message_id=ANY($3))`, tenant, conversation, ids)
	return err
}
