// Package limits implements shared admission and conservative generation accounting.
package limits

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Exceeded struct{ RetryAfter time.Duration }

func (e *Exceeded) Error() string {
	return "лимит исчерпан, попробуйте позже"
}

type Store struct {
	Pool                               *pgxpool.Pool
	DailyBudget                        int64
	GlobalConcurrent, TenantConcurrent int
}

func (s *Store) Allow(ctx context.Context, key string, limit int, window time.Duration) (time.Duration, error) {
	hash := sha256.Sum256([]byte(key))
	if _, err := s.Pool.Exec(ctx, `DELETE FROM resource_limits WHERE key IN (SELECT key FROM resource_limits WHERE expires_at <= clock_timestamp() LIMIT 500)`); err != nil {
		return 0, err
	}
	var n int
	var wait float64
	err := s.Pool.QueryRow(ctx, `INSERT INTO resource_limits VALUES ($1,1,clock_timestamp()+$3*interval '1 second')
 ON CONFLICT (key) DO UPDATE SET
 attempts=CASE WHEN resource_limits.expires_at<=clock_timestamp() THEN 1 ELSE LEAST(resource_limits.attempts+1,$2+1) END,
 expires_at=CASE WHEN resource_limits.expires_at<=clock_timestamp() THEN EXCLUDED.expires_at ELSE resource_limits.expires_at END
 RETURNING attempts,GREATEST(0,EXTRACT(EPOCH FROM expires_at-clock_timestamp()))::float8`, hex.EncodeToString(hash[:]), limit, window.Seconds()).Scan(&n, &wait)
	if err != nil {
		return 0, err
	}
	if n > limit {
		return time.Duration(wait * float64(time.Second)), nil
	}
	return 0, nil
}

// reserve keeps a dedicated session for advisory locks. A process crash releases
// capacity but leaves the upfront charge intact. No lease can expire mid-call.
func (s *Store) reserve(ctx context.Context, tenant uuid.UUID, amount int64) (*pgx.Conn, time.Time, error) {
	conn, err := pgx.ConnectConfig(ctx, s.Pool.Config().ConnConfig.Copy())
	if err != nil {
		return nil, time.Time{}, err
	}
	fail := func(err error) (*pgx.Conn, time.Time, error) { release(conn); return nil, time.Time{}, err }
	for _, group := range []struct {
		key   string
		slots int
	}{{"global", s.GlobalConcurrent}, {tenant.String(), s.TenantConcurrent}} {
		acquired := false
		for slot := 0; slot < group.slots; slot++ {
			var ok bool
			err = conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtextextended($1, 7731))`, fmt.Sprintf("closerai:generation:%s:%d", group.key, slot)).Scan(&ok)
			if err != nil {
				return fail(err)
			}
			if ok {
				acquired = true
				break
			}
		}
		if !acquired {
			return fail(&Exceeded{time.Second})
		}
	}
	var day time.Time
	err = conn.QueryRow(ctx, `INSERT INTO generation_budgets (tenant_id,day,spent)
 SELECT $1,(clock_timestamp() AT TIME ZONE 'UTC')::date,$2::bigint WHERE $2::bigint <= $3::bigint
 ON CONFLICT (tenant_id,day) DO UPDATE SET spent=generation_budgets.spent+EXCLUDED.spent
 WHERE generation_budgets.spent+EXCLUDED.spent <= $3
 RETURNING day`, tenant, amount, s.DailyBudget).Scan(&day)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			now := time.Now().UTC()
			return fail(&Exceeded{now.Truncate(24 * time.Hour).Add(24 * time.Hour).Sub(now)})
		}
		return fail(err)
	}
	return conn, day, nil
}

func release(conn *pgx.Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = conn.Close(ctx)
}

type tenantKey struct{}

func WithTenant(ctx context.Context, id uuid.UUID) context.Context {
	return context.WithValue(ctx, tenantKey{}, id)
}
