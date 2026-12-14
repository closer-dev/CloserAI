package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log/slog"

	"closerai/internal/auth/domain"
)

type ResetNotifier interface {
	SendPasswordReset(ctx context.Context, u domain.User, token string) error
}

// ResetTokenHash is intentionally separate from six-digit email verification codes.
func ResetTokenHash(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

func (s *Service) ForgotPassword(ctx context.Context, email string) error {
	u, err := s.Users.ByEmail(ctx, domain.NormalizeEmail(email))
	if errors.Is(err, domain.ErrUserNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if !u.IsActive {
		return nil
	}
	var entropy [32]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		return err
	}
	token := base64.RawURLEncoding.EncodeToString(entropy[:])
	issued, err := s.Resets.Issue(ctx, u, ResetTokenHash(token))
	if err != nil || !issued {
		return err
	}
	// Mail delivery errors must not reveal that the address exists. Never log
	// the error from an external sender: it may contain the message/token.
	if err := s.ResetNotifier.SendPasswordReset(ctx, u, token); err != nil {
		slog.ErrorContext(ctx, "password reset delivery failed", "user_id", u.ID)
	}
	return nil
}

func (s *Service) ResetPassword(ctx context.Context, token, password string) error {
	if !validNewPassword(password) {
		return domain.ErrInvalidPassword
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 || base64.RawURLEncoding.EncodeToString(raw) != token {
		return domain.ErrInvalidResetToken
	}
	hash, err := s.Hasher.Hash(password)
	if err != nil {
		return err
	}
	return s.Resets.Reset(ctx, ResetTokenHash(token), hash)
}
