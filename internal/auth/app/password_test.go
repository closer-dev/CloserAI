package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"closerai/internal/auth/domain"
	"closerai/internal/kernel"
)

func TestChangePassword(t *testing.T) {
	for _, role := range []kernel.Role{kernel.RoleOwner, kernel.RoleOperator} {
		t.Run(string(role), func(t *testing.T) {
			e := newEnv(t)
			u, err := e.users.Create(context.Background(), domain.User{TenantID: uuid.New(), Email: "user@example.com", IsActive: true, Role: role, PasswordHash: "h:old-password"})
			require.NoError(t, err)
			id := u.Identity()
			require.NoError(t, e.svc.ChangePassword(context.Background(), id, ChangePasswordCmd{"old-password", "новый-пароль"}))
			after := e.users.byID[u.ID]
			require.Equal(t, id.AuthVersion+1, after.AuthVersion)
			require.Equal(t, u.IsActive, after.IsActive)
			require.Equal(t, u.Role, after.Role)
			_, err = e.svc.currentUser(context.Background(), id)
			require.ErrorIs(t, err, domain.ErrInvalidSession)
			_, _, err = e.svc.Login(context.Background(), LoginCmd{u.Email, "old-password"})
			require.ErrorIs(t, err, domain.ErrInvalidCredentials)
			_, _, err = e.svc.Login(context.Background(), LoginCmd{u.Email, "новый-пароль"})
			require.NoError(t, err)
		})
	}
}

func TestChangePasswordRejectsInvalidInputAndSession(t *testing.T) {
	for _, tc := range []struct {
		name, current, next string
		alter               func(*domain.User)
		want                error
	}{
		{name: "wrong current", current: "wrong", next: "new-password", want: domain.ErrCurrentPassword},
		{name: "empty current", next: "new-password", want: domain.ErrCurrentPassword},
		{name: "short", current: "old-password", next: "1234567", want: domain.ErrInvalidPassword},
		{name: "empty", current: "old-password", want: domain.ErrInvalidPassword},
		{name: "bytes limit", current: "old-password", next: strings.Repeat("я", 37), want: domain.ErrInvalidPassword},
		{name: "inactive", current: "old-password", next: "new-password", alter: func(u *domain.User) { u.IsActive = false }, want: domain.ErrInvalidSession},
		{name: "revoked", current: "old-password", next: "new-password", alter: func(u *domain.User) { u.AuthVersion++ }, want: domain.ErrInvalidSession},
		{name: "foreign tenant", current: "old-password", next: "new-password", alter: func(u *domain.User) { u.TenantID = uuid.New() }, want: domain.ErrInvalidSession},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			u, err := e.users.Create(context.Background(), domain.User{TenantID: uuid.New(), IsActive: true, PasswordHash: "h:old-password"})
			require.NoError(t, err)
			id := u.Identity()
			if tc.alter != nil {
				tc.alter(&u)
				e.users.byID[u.ID] = u
			}
			err = e.svc.ChangePassword(context.Background(), id, ChangePasswordCmd{tc.current, tc.next})
			require.ErrorIs(t, err, tc.want)
			require.Equal(t, u, e.users.byID[u.ID])
		})
	}
}

type failingPasswordHasher struct{ plainHasher }

func (failingPasswordHasher) Hash(string) (string, error) { return "", errors.New("hash failed") }

func TestChangePasswordHashFailure(t *testing.T) {
	e := newEnv(t)
	u, err := e.users.Create(context.Background(), domain.User{TenantID: uuid.New(), IsActive: true, PasswordHash: "h:old-password"})
	require.NoError(t, err)
	e.svc.Hasher = failingPasswordHasher{}
	require.EqualError(t, e.svc.ChangePassword(context.Background(), u.Identity(), ChangePasswordCmd{"old-password", "new-password"}), "hash failed")
	require.Equal(t, u, e.users.byID[u.ID])
}
