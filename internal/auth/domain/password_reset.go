package domain

import (
	"context"
	"errors"
	"time"
)

const PasswordResetTTL = 30 * time.Minute
const PasswordResetCooldown = time.Minute

var ErrInvalidResetToken = errors.New("auth: invalid or expired password reset token")

// PasswordResetRepository owns the atomic issuance and consumption operations.
// Tokens are bound to auth_version, so access changes invalidate them too.
type PasswordResetRepository interface {
	Issue(ctx context.Context, u User, tokenHash string) (issued bool, err error)
	Reset(ctx context.Context, tokenHash, passwordHash string) error
}
