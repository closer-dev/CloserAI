package api_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"closerai/internal/auth/api"
	"closerai/internal/auth/app"
	"closerai/internal/auth/domain"
	"closerai/internal/auth/infra/security"
	"closerai/internal/kernel"
)

type users struct {
	domain.UserRepository
	rows map[uuid.UUID]domain.User
	err  error
}

func (u *users) ByID(_ context.Context, tenantID, id uuid.UUID) (domain.User, error) {
	if u.err != nil {
		return domain.User{}, u.err
	}
	row, ok := u.rows[id]
	if !ok || row.TenantID != tenantID {
		return domain.User{}, domain.ErrUserNotFound
	}
	return row, nil
}
func (u *users) LockTenant(context.Context, uuid.UUID) error { return nil }
func (u *users) CountActiveOwners(_ context.Context, tenantID uuid.UUID) (int64, error) {
	var n int64
	for _, row := range u.rows {
		if row.TenantID == tenantID && row.IsActive && row.Role == kernel.RoleOwner {
			n++
		}
	}
	return n, nil
}
func (u *users) UpdateAccess(_ context.Context, row domain.User) (domain.User, error) {
	row.AuthVersion++
	u.rows[row.ID] = row
	return row, nil
}
func (u *users) RevokeSessions(ctx context.Context, tenantID, id uuid.UUID) error {
	row, err := u.ByID(ctx, tenantID, id)
	if err != nil {
		return err
	}
	row.AuthVersion++
	u.rows[id] = row
	return nil
}

type tx struct{}

func (tx) Do(ctx context.Context, f func(context.Context) error) error { return f(ctx) }

func TestAccessHTTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	now := time.Now()
	owner := domain.User{ID: uuid.New(), TenantID: uuid.New(), Role: kernel.RoleOwner, IsActive: true, EmailVerifiedAt: &now}
	op := domain.User{ID: uuid.New(), TenantID: owner.TenantID, Role: kernel.RoleOperator, IsActive: true, EmailVerifiedAt: &now}
	foreign := domain.User{ID: uuid.New(), TenantID: uuid.New(), Role: kernel.RoleOperator, IsActive: true}
	repo := &users{rows: map[uuid.UUID]domain.User{owner.ID: owner, op.ID: op, foreign.ID: foreign}}
	tokens := security.NewJWT("test-secret")
	ownerToken, err := tokens.Issue(owner.Identity())
	require.NoError(t, err)
	opToken, err := tokens.Issue(op.Identity())
	require.NoError(t, err)
	svc := &app.Service{Deps: app.Deps{Users: repo, Tokens: tokens, Tx: tx{}}}
	h := api.NewHandler(svc, api.Config{SessionTTL: security.TokenTTL})
	router := gin.New()
	h.Routes(router.Group("/api"))
	request := func(method, path, body, token string, cookie bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if cookie {
			req.AddCookie(&http.Cookie{Name: "closer_session", Value: token})
		} else if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		return res
	}
	path := "/users/" + op.ID.String()
	require.Equal(t, 401, request("PATCH", path, `{"is_active":false}`, "", false).Code)
	require.Equal(t, 403, request("PATCH", path, `{"is_active":false}`, opToken, false).Code)
	require.Equal(t, 404, request("PATCH", "/users/"+foreign.ID.String(), `{"is_active":false}`, ownerToken, false).Code)
	for _, body := range []string{`{}`, `{"role":"admin"}`, `{"is_active":"false"}`} {
		require.Equal(t, 400, request("PATCH", path, body, ownerToken, false).Code)
	}
	require.Equal(t, 409, request("PATCH", "/users/"+owner.ID.String(), `{"is_active":false}`, ownerToken, false).Code)
	require.Equal(t, 200, request("PATCH", path, `{"is_active":false}`, ownerToken, true).Code)
	require.Equal(t, 401, request("GET", "/me", "", opToken, true).Code)
	require.Equal(t, 200, request("PATCH", path, `{"is_active":true}`, ownerToken, false).Code)
	require.Equal(t, 401, request("GET", "/me", "", opToken, false).Code)

	repo.err = errors.New("database offline")
	require.Equal(t, 503, request("GET", "/me", "", ownerToken, false).Code)
	repo.err = nil
	res := request("POST", "/auth/logout-all", "", ownerToken, true)
	require.Equal(t, 204, res.Code)
	require.Len(t, res.Result().Cookies(), 1)
	require.Equal(t, -1, res.Result().Cookies()[0].MaxAge)
	require.Equal(t, 401, request("GET", "/me", "", ownerToken, false).Code)
}
