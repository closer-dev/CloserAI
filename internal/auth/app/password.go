package app

import (
	"context"
	"log/slog"
	"unicode/utf8"

	"closerai/internal/auth/domain"
	"closerai/internal/kernel"
)

type ChangePasswordCmd struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

func validNewPassword(password string) bool {
	return utf8.ValidString(password) && utf8.RuneCountInString(password) >= 8 && len(password) <= 72
}

func (s *Service) ChangePassword(ctx context.Context, actor kernel.Identity, cmd ChangePasswordCmd) error {
	// bcrypt accepts at most 72 bytes, including for non-ASCII passwords.
	if !validNewPassword(cmd.NewPassword) {
		return domain.ErrInvalidPassword
	}
	u, err := s.currentUser(ctx, actor)
	if err != nil {
		return err
	}
	if !s.Hasher.Matches(u.PasswordHash, cmd.CurrentPassword) {
		return domain.ErrCurrentPassword
	}
	hash, err := s.Hasher.Hash(cmd.NewPassword)
	if err != nil {
		return err
	}
	// The conditional update rejects concurrent changes, revocations and
	// deactivation that occurred while checking or hashing the password.
	if err := s.Users.ChangePassword(ctx, u.TenantID, u.ID, u.AuthVersion, hash); err != nil {
		return err
	}
	slog.InfoContext(ctx, "user password changed", "actor_id", u.ID, "tenant_id", u.TenantID)
	return nil
}
