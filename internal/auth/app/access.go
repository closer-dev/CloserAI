package app

import (
	"context"
	"errors"
	"log/slog"

	"github.com/google/uuid"

	"closerai/internal/auth/domain"
	"closerai/internal/kernel"
)

func (s *Service) currentUser(ctx context.Context, id kernel.Identity) (domain.User, error) {
	u, err := s.Users.ByID(ctx, id.TenantID, id.UserID)
	if errors.Is(err, domain.ErrUserNotFound) {
		return domain.User{}, domain.ErrInvalidSession
	}
	if err != nil {
		return domain.User{}, err
	}
	if !u.IsActive || u.AuthVersion != id.AuthVersion {
		return domain.User{}, domain.ErrInvalidSession
	}
	return u, nil
}

type UpdateUserCmd struct {
	Role     *kernel.Role
	IsActive *bool
}

func (s *Service) UpdateUser(ctx context.Context, actor kernel.Identity, userID uuid.UUID, cmd UpdateUserCmd) (domain.User, error) {
	if cmd.Role == nil && cmd.IsActive == nil {
		return domain.User{}, domain.ErrEmptyUpdate
	}
	if cmd.Role != nil && !cmd.Role.Valid() {
		return domain.User{}, domain.ErrInvalidRole
	}
	var updated domain.User
	changed := false
	err := s.Tx.Do(ctx, func(ctx context.Context) error {
		// Lock before reading either user: concurrent changes must recheck the
		// actor's authority and the owner count after the previous commit.
		if err := s.Users.LockTenant(ctx, actor.TenantID); err != nil {
			return err
		}
		owner, err := s.currentUser(ctx, actor)
		if err != nil {
			return err
		}
		if owner.Role != kernel.RoleOwner || !owner.EmailVerified() {
			return domain.ErrAccessDenied
		}
		u, err := s.Users.ByID(ctx, actor.TenantID, userID)
		if err != nil {
			return err
		}
		updated = u
		if cmd.Role != nil {
			updated.Role = *cmd.Role
		}
		if cmd.IsActive != nil {
			updated.IsActive = *cmd.IsActive
		}
		if updated.Role == u.Role && updated.IsActive == u.IsActive {
			return nil
		}
		if u.IsActive && u.Role == kernel.RoleOwner && (!updated.IsActive || updated.Role != kernel.RoleOwner) {
			count, err := s.Users.CountActiveOwners(ctx, actor.TenantID)
			if err != nil {
				return err
			}
			if count <= 1 {
				return domain.ErrLastOwner
			}
		}
		updated, err = s.Users.UpdateAccess(ctx, updated)
		changed = err == nil
		return err
	})
	if err != nil {
		return domain.User{}, err
	}
	if changed {
		slog.InfoContext(ctx, "user access changed", "actor_id", actor.UserID, "tenant_id", actor.TenantID,
			"user_id", updated.ID, "role", updated.Role, "is_active", updated.IsActive)
	}
	return updated, nil
}

func (s *Service) LogoutAll(ctx context.Context, actor kernel.Identity) error {
	if err := s.Users.RevokeSessions(ctx, actor.TenantID, actor.UserID); err != nil {
		return err
	}
	slog.InfoContext(ctx, "user sessions revoked", "actor_id", actor.UserID, "tenant_id", actor.TenantID)
	return nil
}
