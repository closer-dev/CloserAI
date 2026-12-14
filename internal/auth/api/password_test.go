package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"closerai/internal/auth/api"
	"closerai/internal/auth/app"
	"closerai/internal/auth/domain"
	"closerai/internal/auth/infra/security"
	"closerai/internal/kernel"
)

func (u *users) ChangePassword(ctx context.Context, tenantID, id uuid.UUID, version int64, hash string) error {
	row, err := u.ByID(ctx, tenantID, id)
	if err != nil || !row.IsActive || row.AuthVersion != version {
		return domain.ErrInvalidSession
	}
	row.PasswordHash = hash
	row.AuthVersion++
	u.rows[id] = row
	return nil
}

func TestPasswordChangeHTTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, role := range []kernel.Role{kernel.RoleOwner, kernel.RoleOperator} {
		t.Run(string(role), func(t *testing.T) {
			hasher := security.Bcrypt{}
			hash, err := hasher.Hash("old-password")
			require.NoError(t, err)
			// An active session is sufficient, even before email verification.
			u := domain.User{ID: uuid.New(), TenantID: uuid.New(), Role: role, IsActive: true, PasswordHash: hash}
			repo := &users{rows: map[uuid.UUID]domain.User{u.ID: u}}
			tokens := security.NewJWT("password-test")
			raw, err := tokens.Issue(u.Identity())
			require.NoError(t, err)
			svc := &app.Service{Deps: app.Deps{Users: repo, Tokens: tokens, Hasher: hasher}}
			router := gin.New()
			api.NewHandler(svc, api.Config{ResetLimiter: &resetLimits{counts: map[string]int{}}}).Routes(router.Group("/api"))
			request := func(body, token string) *httptest.ResponseRecorder {
				req := httptest.NewRequest("POST", "/api/auth/password/change", strings.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				if token != "" {
					req.AddCookie(&http.Cookie{Name: "closer_session", Value: token})
				}
				res := httptest.NewRecorder()
				router.ServeHTTP(res, req)
				return res
			}
			valid := `{"current_password":"old-password","new_password":"new-password"}`
			require.Equal(t, 401, request(valid, "").Code)
			for _, body := range []string{`{`, `{}`, `{"current_password":123,"new_password":"new-password"}`, `{"current_password":"old-password","new_password":"short"}`, `{"current_password":"wrong","new_password":"new-password"}`} {
				res := request(body, raw)
				require.Equal(t, 400, res.Code, res.Body.String())
				require.Empty(t, res.Result().Cookies())
				require.Equal(t, u, repo.rows[u.ID])
			}
			// Enforce the bcrypt byte limit for UTF-8 input at the API boundary.
			body, err := json.Marshal(map[string]string{"current_password": "old-password", "new_password": strings.Repeat("я", 37)})
			require.NoError(t, err)
			require.Equal(t, 400, request(string(body), raw).Code)
			res := request(valid, raw)
			require.Equal(t, 204, res.Code)
			require.Empty(t, res.Body.String())
			require.Len(t, res.Result().Cookies(), 1)
			require.Equal(t, -1, res.Result().Cookies()[0].MaxAge)
			require.True(t, hasher.Matches(repo.rows[u.ID].PasswordHash, "new-password"))
			require.False(t, hasher.Matches(repo.rows[u.ID].PasswordHash, "old-password"))
			require.Equal(t, 401, request(valid, raw).Code)
			_, err = svc.Authenticate(context.Background(), raw)
			require.ErrorIs(t, err, domain.ErrInvalidSession)
		})
	}
}

func TestPasswordChangeAccountLimit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	u := domain.User{ID: uuid.New(), TenantID: uuid.New(), Role: kernel.RoleOwner, IsActive: true}
	repo := &users{rows: map[uuid.UUID]domain.User{u.ID: u}}
	tokens := security.NewJWT("password-limit-test")
	raw, err := tokens.Issue(u.Identity())
	require.NoError(t, err)
	// The limiter must reject before any bcrypt work (no hasher is installed).
	svc := &app.Service{Deps: app.Deps{Users: repo, Tokens: tokens}}
	limiter := &resetLimits{counts: map[string]int{app.ResetTokenHash("password-change:account:" + u.ID.String()): 10}}
	router := gin.New()
	api.NewHandler(svc, api.Config{ResetLimiter: limiter}).Routes(router.Group("/api"))
	for _, ip := range []string{"192.0.2.1:123", "192.0.2.2:456"} {
		req := httptest.NewRequest("POST", "/api/auth/password/change", strings.NewReader(`{"current_password":"wrong","new_password":"new-password"}`))
		req.RemoteAddr = ip
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+raw)
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		require.Equal(t, 429, res.Code)
		require.Equal(t, "2", res.Header().Get("Retry-After"))
		require.Equal(t, u, repo.rows[u.ID])
	}
}
