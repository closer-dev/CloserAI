package postgres

import (
	"context"
	"errors"

	"closerai/internal/conversation/domain"
	"closerai/internal/platform/db"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// River's rescuer may discard a job that crashed on its last attempt before
// reaching BeginDelivery. Pending questions are durable and can be requeued.
func (r *Repository) OrphanQuestions(ctx context.Context) ([]domain.DeliveryAttempt, error) {
	rows, err := db.Executor(ctx, r.pool).Query(ctx, `SELECT DISTINCT ON (c.id) c.tenant_id,c.id,p.message_id
 FROM pending_replies p JOIN messages m ON m.id=p.message_id
 JOIN conversations c ON c.id=p.conversation_id
 WHERE c.status='bot' AND m.created_at < now()-interval '5 minutes'
 AND NOT EXISTS (SELECT 1 FROM river_job j WHERE j.kind='conversation.reply'
   AND j.args->>'conversation_id'=c.id::text
   AND j.state IN ('available','pending','retryable','running','scheduled'))
 ORDER BY c.id,p.message_id LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []domain.DeliveryAttempt
	for rows.Next() {
		var a domain.DeliveryAttempt
		if err := rows.Scan(&a.TenantID, &a.ConversationID, &a.MessageID); err != nil {
			return nil, err
		}
		result = append(result, a)
	}
	return result, rows.Err()
}

// Old attempts are swept even when River exhausted its last attempt during a
// process crash. Five minutes exceeds ReplyWorker's three minute deadline.
func (r *Repository) UncertainDeliveries(ctx context.Context) ([]domain.DeliveryAttempt, error) {
	rows, err := db.Executor(ctx, r.pool).Query(ctx, `SELECT c.tenant_id,c.id,a.message_id
 FROM reply_delivery_attempts a JOIN messages m ON m.id=a.message_id
 JOIN conversations c ON c.id=m.conversation_id
 WHERE NOT a.completed AND a.started_at < now()-interval '5 minutes'
 ORDER BY a.started_at,a.message_id LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []domain.DeliveryAttempt
	for rows.Next() {
		var a domain.DeliveryAttempt
		if err := rows.Scan(&a.TenantID, &a.ConversationID, &a.MessageID); err != nil {
			return nil, err
		}
		result = append(result, a)
	}
	return result, rows.Err()
}

func (r *Repository) ResolveDelivery(ctx context.Context, tenant, conv uuid.UUID, message int64) error {
	_, err := db.Executor(ctx, r.pool).Exec(ctx, `UPDATE reply_delivery_attempts a SET completed=true,reconciled=true
 FROM messages m,conversations c WHERE a.message_id=m.id AND m.conversation_id=c.id AND c.tenant_id=$1 AND c.id=$2 AND m.id=$3`, tenant, conv, message)
	return err
}

func (r *Repository) Delivery(ctx context.Context, tenant, conv uuid.UUID, message int64) (domain.DeliveryState, error) {
	var completed bool
	err := db.Executor(ctx, r.pool).QueryRow(ctx, `SELECT a.completed FROM reply_delivery_attempts a
 JOIN messages m ON m.id=a.message_id JOIN conversations c ON c.id=m.conversation_id
 WHERE c.tenant_id=$1 AND c.id=$2 AND m.id=$3`, tenant, conv, message).Scan(&completed)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if completed {
		return domain.DeliveryCompleted, err
	}
	return domain.DeliveryUncertain, err
}

// BeginDelivery deliberately bypasses the caller's transaction. The attempt
// must survive its rollback (including a worker killed after Telegram sends).
// Call only while holding the conversation row lock. A short-lived dedicated
// connection avoids pool starvation when all pooled connections hold locks.
func (r *Repository) BeginDelivery(ctx context.Context, tenant, conv uuid.UUID, message int64) (domain.DeliveryState, error) {
	conn, err := pgx.ConnectConfig(ctx, r.pool.Config().ConnConfig.Copy())
	if err != nil {
		return "", err
	}
	defer conn.Close(context.Background())
	result, err := conn.Exec(ctx, `INSERT INTO reply_delivery_attempts(message_id)
 SELECT m.id FROM messages m JOIN conversations c ON c.id=m.conversation_id
 WHERE c.tenant_id=$1 AND c.id=$2 AND m.id=$3 AND m.sender='customer'
 ON CONFLICT DO NOTHING`, tenant, conv, message)
	if err != nil {
		return "", err
	}
	if result.RowsAffected() == 1 {
		return domain.DeliveryNew, nil
	}
	var completed bool
	err = conn.QueryRow(ctx, `SELECT a.completed FROM reply_delivery_attempts a
 JOIN messages m ON m.id=a.message_id JOIN conversations c ON c.id=m.conversation_id
 WHERE c.tenant_id=$1 AND c.id=$2 AND m.id=$3`, tenant, conv, message).Scan(&completed)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", domain.ErrNotFound
	}
	if completed {
		return domain.DeliveryCompleted, err
	}
	return domain.DeliveryUncertain, err
}

// FinishDelivery participates in the dispatch transaction. On rollback the
// durable fence stays uncertain. A confirmed rejection removes it for retry.
func (r *Repository) FinishDelivery(ctx context.Context, tenant, conv uuid.UUID, message int64, completed bool) error {
	query := `DELETE FROM reply_delivery_attempts a USING messages m, conversations c
 WHERE a.message_id=m.id AND m.conversation_id=c.id AND c.tenant_id=$1 AND c.id=$2 AND m.id=$3`
	if completed {
		query = `UPDATE reply_delivery_attempts a SET completed=true FROM messages m, conversations c
 WHERE a.message_id=m.id AND m.conversation_id=c.id AND c.tenant_id=$1 AND c.id=$2 AND m.id=$3`
	}
	_, err := db.Executor(ctx, r.pool).Exec(ctx, query, tenant, conv, message)
	return err
}
