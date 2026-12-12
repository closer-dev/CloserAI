package app

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"closerai/internal/auth/domain"
	"closerai/internal/kernel"
)

type identityTokens struct {
	plainTokens
	id kernel.Identity
}

func (t identityTokens) Parse(string) (kernel.Identity, error) { return t.id, nil }

func verifiedOwner(t *testing.T, e env) domain.User {
	t.Helper()
	u := e.register(t)
	u, _, err := e.svc.VerifyEmail(context.Background(), u.Identity(), "123456")
	require.NoError(t, err)
	return u
}

func TestAccessChangesRevokeSessionsAndPreventResurrection(t *testing.T) {
	e := newEnv(t)
	owner := verifiedOwner(t, e)
	ctx := context.Background()
	op, err := e.svc.CreateUser(ctx, owner.TenantID, CreateUserCmd{Name: "Op", Email: "op@example.com", Password: "password1", Role: kernel.RoleOperator})
	require.NoError(t, err)
	e.svc.Tokens = identityTokens{id: op.Identity()}
	_, err = e.svc.Authenticate(ctx, "old-token")
	require.NoError(t, err)

	u, err := e.svc.UpdateUser(ctx, owner.Identity(), op.ID, UpdateUserCmd{IsActive: new(false)})
	require.NoError(t, err)
	require.False(t, u.IsActive)
	require.EqualValues(t, 1, u.AuthVersion)
	_, err = e.svc.Authenticate(ctx, "old-token")
	require.ErrorIs(t, err, domain.ErrInvalidSession)
	_, _, err = e.svc.Login(ctx, LoginCmd{Email: op.Email, Password: "password1"})
	require.ErrorIs(t, err, domain.ErrInvalidCredentials)

	u, err = e.svc.UpdateUser(ctx, owner.Identity(), op.ID, UpdateUserCmd{IsActive: new(true)})
	require.NoError(t, err)
	require.EqualValues(t, 2, u.AuthVersion)
	_, err = e.svc.Authenticate(ctx, "old-token")
	require.ErrorIs(t, err, domain.ErrInvalidSession)
	_, _, err = e.svc.Login(ctx, LoginCmd{Email: op.Email, Password: "password1"})
	require.NoError(t, err)
	e.svc.Tokens = identityTokens{id: u.Identity()}
	_, err = e.svc.Authenticate(ctx, "new-token")
	require.NoError(t, err)
}

func TestAccessOwnerInvariantAndTenantIsolation(t *testing.T) {
	e := newEnv(t)
	owner := verifiedOwner(t, e)
	ctx := context.Background()
	for _, cmd := range []UpdateUserCmd{{IsActive: new(false)}, {Role: new(kernel.RoleOperator)}} {
		_, err := e.svc.UpdateUser(ctx, owner.Identity(), owner.ID, cmd)
		require.ErrorIs(t, err, domain.ErrLastOwner)
	}
	other, err := e.users.Create(ctx, domain.User{TenantID: uuid.New(), IsActive: true, Role: kernel.RoleOwner})
	require.NoError(t, err)
	_, err = e.svc.UpdateUser(ctx, owner.Identity(), other.ID, UpdateUserCmd{IsActive: new(false)})
	require.ErrorIs(t, err, domain.ErrUserNotFound)
	require.True(t, e.users.byID[other.ID].IsActive)

	second, err := e.svc.CreateUser(ctx, owner.TenantID, CreateUserCmd{Name: "Second", Email: "second@example.com", Password: "password1", Role: kernel.RoleOwner})
	require.NoError(t, err)
	_, err = e.svc.UpdateUser(ctx, owner.Identity(), second.ID, UpdateUserCmd{})
	require.ErrorIs(t, err, domain.ErrEmptyUpdate)
	_, err = e.svc.UpdateUser(ctx, owner.Identity(), second.ID, UpdateUserCmd{Role: new(kernel.Role("admin"))})
	require.ErrorIs(t, err, domain.ErrInvalidRole)
	u, err := e.svc.UpdateUser(ctx, owner.Identity(), second.ID, UpdateUserCmd{Role: new(kernel.RoleOwner)})
	require.NoError(t, err)
	require.Zero(t, u.AuthVersion, "unchanged access must not revoke sessions")

	u, err = e.svc.UpdateUser(ctx, owner.Identity(), owner.ID, UpdateUserCmd{Role: new(kernel.RoleOperator)})
	require.NoError(t, err)
	require.Equal(t, kernel.RoleOperator, u.Role)
	_, err = e.svc.UpdateUser(ctx, owner.Identity(), second.ID, UpdateUserCmd{IsActive: new(false)})
	require.ErrorIs(t, err, domain.ErrInvalidSession, "authority must be rechecked inside the transaction")
	_, err = e.svc.UpdateUser(ctx, u.Identity(), second.ID, UpdateUserCmd{IsActive: new(false)})
	require.ErrorIs(t, err, domain.ErrAccessDenied)
}

func TestAuthenticateUsesCurrentStateAndLogoutAll(t *testing.T) {
	e := newEnv(t)
	owner := verifiedOwner(t, e)
	ctx := context.Background()
	stale := owner.Identity()
	stale.Role, stale.EmailVerified = kernel.RoleOperator, false
	e.svc.Tokens = identityTokens{id: stale}
	id, err := e.svc.Authenticate(ctx, "token")
	require.NoError(t, err)
	require.Equal(t, owner.Identity(), id, "role and verification come from the database")
	require.NoError(t, e.svc.LogoutAll(ctx, id))
	_, err = e.svc.Authenticate(ctx, "token")
	require.ErrorIs(t, err, domain.ErrInvalidSession)
	stale.TenantID = uuid.New()
	e.svc.Tokens = identityTokens{id: stale}
	_, err = e.svc.Authenticate(ctx, "token")
	require.ErrorIs(t, err, domain.ErrInvalidSession)
}

type failedUsers struct{ domain.UserRepository }

var errDatabase = errors.New("database unavailable")

func (failedUsers) ByID(context.Context, uuid.UUID, uuid.UUID) (domain.User, error) {
	return domain.User{}, errDatabase
}

func TestAuthenticatePreservesDatabaseFailure(t *testing.T) {
	e := newEnv(t)
	e.svc.Tokens = identityTokens{id: kernel.Identity{UserID: uuid.New(), TenantID: uuid.New()}}
	e.svc.Users = failedUsers{}
	_, err := e.svc.Authenticate(context.Background(), "token")
	require.ErrorIs(t, err, errDatabase)
}
