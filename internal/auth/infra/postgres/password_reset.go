package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"closerai/internal/auth/domain"
)

type PasswordResetRepository struct{ pool *pgxpool.Pool }

func NewPasswordResetRepository(pool *pgxpool.Pool) *PasswordResetRepository {
	return &PasswordResetRepository{pool: pool}
}

func (r *PasswordResetRepository) Issue(ctx context.Context, u domain.User, tokenHash string) (bool, error) {
	issued := false
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		// Always lock user before token, including on reset, to serialize with
		// concurrent issuance, password changes and deactivation without deadlocks.
		var id uuid.UUID
		err := tx.QueryRow(ctx, `SELECT id FROM users WHERE id=$1 AND is_active AND auth_version=$2 FOR UPDATE`, u.ID, u.AuthVersion).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO password_resets (user_id, token_hash, auth_version, issued_at, expires_at)
		VALUES ($1,$2,$3,clock_timestamp(),clock_timestamp()+$4 * interval '1 second')
		ON CONFLICT (user_id) DO UPDATE SET token_hash=EXCLUDED.token_hash,
		auth_version=EXCLUDED.auth_version, issued_at=EXCLUDED.issued_at, expires_at=EXCLUDED.expires_at, used_at=NULL
		WHERE password_resets.issued_at <= clock_timestamp()-$5 * interval '1 second'`,
			u.ID, tokenHash, u.AuthVersion, domain.PasswordResetTTL.Seconds(), domain.PasswordResetCooldown.Seconds())
		issued = err == nil && tag.RowsAffected() == 1
		return err
	})
	return issued, err
}

func (r *PasswordResetRepository) Reset(ctx context.Context, tokenHash, passwordHash string) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		var id uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT u.id FROM users u JOIN password_resets p ON p.user_id=u.id
		WHERE p.token_hash=$1 FOR UPDATE OF u`, tokenHash).Scan(&id); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return domain.ErrInvalidResetToken
			}
			return err
		}
		// Recheck after the lock: issuance/reset may have changed the row while waiting.
		tag, err := tx.Exec(ctx, `UPDATE password_resets p SET used_at=clock_timestamp()
		FROM users u WHERE p.user_id=u.id AND u.id=$1 AND p.token_hash=$2
		AND p.used_at IS NULL AND p.expires_at > clock_timestamp()
		AND u.is_active AND u.auth_version=p.auth_version`, id, tokenHash)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return domain.ErrInvalidResetToken
		}
		_, err = tx.Exec(ctx, `UPDATE users SET password_hash=$2, auth_version=auth_version+1 WHERE id=$1`, id, passwordHash)
		return err
	})
}

// Allow uses a shared, persisted window per hashed IP/email/token key. Expired
// keys are removed on traffic; no unbounded history of old windows is retained.
func (r *PasswordResetRepository) Allow(ctx context.Context, key string, limit int, window time.Duration) (time.Duration, error) {
	if _, err := r.pool.Exec(ctx, `DELETE FROM password_reset_limits WHERE expires_at <= clock_timestamp()`); err != nil {
		return 0, err
	}
	var attempts int
	var wait float64
	err := r.pool.QueryRow(ctx, `INSERT INTO password_reset_limits (key,attempts,expires_at)
	VALUES ($1,1,clock_timestamp()+$3 * interval '1 second')
	ON CONFLICT (key) DO UPDATE SET
	attempts=CASE WHEN password_reset_limits.expires_at <= clock_timestamp() THEN 1 ELSE LEAST(password_reset_limits.attempts+1,$2+1) END,
	expires_at=CASE WHEN password_reset_limits.expires_at <= clock_timestamp() THEN EXCLUDED.expires_at ELSE password_reset_limits.expires_at END
	RETURNING attempts, GREATEST(0,EXTRACT(EPOCH FROM expires_at-clock_timestamp()))::float8`, key, limit, window.Seconds()).Scan(&attempts, &wait)
	if err != nil {
		return 0, err
	}
	if attempts > limit {
		return time.Duration(wait * float64(time.Second)), nil
	}
	return 0, nil
}
