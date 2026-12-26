package api_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"closerai/internal/auth/api"
	"closerai/internal/auth/app"
	"closerai/internal/auth/domain"
	"closerai/internal/auth/infra/postgres"
	"closerai/internal/auth/infra/security"
	"closerai/internal/kernel"
	"closerai/internal/platform/db"
	"closerai/internal/platform/limits"
)

// Exercise the real HTTP middleware, service, SQL repository and transactions.
func TestAccountAccessPostgresHTTP(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL is required (separate PostgreSQL with pgvector)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := db.Connect(ctx, raw)
	require.NoError(t, err)
	defer pool.Close()
	require.NoError(t, db.Migrate(ctx, pool))
	tenantID := uuid.New()
	_, err = pool.Exec(ctx, "INSERT INTO tenants (id,name) VALUES ($1,'HTTP account acceptance')", tenantID)
	require.NoError(t, err)
	defer func() {
		_, err := pool.Exec(context.Background(), "DELETE FROM tenants WHERE id=$1", tenantID)
		require.NoError(t, err)
	}()
	repo := postgres.NewUserRepository(pool)
	tokens := security.NewJWT("account-acceptance-test-secret")
	svc, err := app.NewService(app.Deps{Users: repo, Tx: db.NewTxManager(pool), Tokens: tokens, Hasher: security.Bcrypt{}})
	require.NoError(t, err)
	create := func(role kernel.Role) domain.User {
		t.Helper()
		hash, err := (security.Bcrypt{}).Hash("password1")
		require.NoError(t, err)
		u, err := domain.NewUser(tenantID, uuid.NewString()+"@example.com", "Acceptance", role, hash)
		require.NoError(t, err)
		u, err = repo.Create(ctx, u)
		require.NoError(t, err)
		u, err = repo.MarkEmailVerified(ctx, u.ID)
		require.NoError(t, err)
		return u
	}
	owner, employee := create(kernel.RoleOwner), create(kernel.RoleOwner)
	issue := func(u domain.User) string {
		t.Helper()
		token, err := tokens.Issue(u.Identity())
		require.NoError(t, err)
		return token
	}
	ownerToken, employeeToken := issue(owner), issue(employee)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	api.NewHandler(svc, api.Config{SessionTTL: security.TokenTTL, ResetLimiter: &limits.Store{Pool: pool}}).Routes(router.Group("/api"))
	request := func(method, path, body, token string, cookie bool) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "/api"+path, strings.NewReader(body))
		req.RemoteAddr = net.JoinHostPort(net.IP(tenantID[:]).String(), "1234")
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
	login := func(password string) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(map[string]string{"email": employee.Email, "password": password})
		require.NoError(t, err)
		return request("POST", "/auth/login", string(body), "", false)
	}
	freshToken := func(password string) string {
		t.Helper()
		res := login(password)
		require.Equal(t, 200, res.Code, res.Body.String())
		require.Len(t, res.Result().Cookies(), 1)
		return res.Result().Cookies()[0].Value
	}
	path := "/users/" + employee.ID.String()
	for _, cookie := range []bool{false, true} {
		require.Equal(t, 200, request("GET", "/me", "", employeeToken, cookie).Code)
	}
	require.Equal(t, 200, request("PATCH", path, `{"role":"operator"}`, ownerToken, false).Code)
	require.Equal(t, 401, request("PATCH", path, `{"role":"owner"}`, employeeToken, true).Code)
	employeeToken = freshToken("password1")
	require.Equal(t, 403, request("PATCH", path, `{"role":"owner"}`, employeeToken, false).Code)
	require.Equal(t, 200, request("PATCH", path, `{"role":"operator"}`, ownerToken, true).Code)
	require.Equal(t, 200, request("GET", "/me", "", employeeToken, false).Code, "no-op preserves sessions")
	require.Equal(t, 200, request("PATCH", path, `{"is_active":false}`, ownerToken, false).Code)
	require.Equal(t, 401, login("password1").Code)
	for _, cookie := range []bool{false, true} {
		require.Equal(t, 401, request("GET", "/me", "", employeeToken, cookie).Code)
	}
	require.Equal(t, 200, request("PATCH", path, `{"is_active":true}`, ownerToken, false).Code)
	require.Equal(t, 401, request("GET", "/me", "", employeeToken, false).Code, "reenabling must not resurrect a session")
	employeeToken = freshToken("password1")
	otherDevice := freshToken("password1")
	res := request("POST", "/auth/logout-all", "", employeeToken, true)
	require.Equal(t, 204, res.Code)
	require.Len(t, res.Result().Cookies(), 1)
	require.Equal(t, -1, res.Result().Cookies()[0].MaxAge)
	for _, token := range []string{employeeToken, otherDevice} {
		require.Equal(t, 401, request("GET", "/me", "", token, false).Code)
	}
	employeeToken = freshToken("password1")
	otherDevice = freshToken("password1")
	require.Equal(t, 400, request("POST", "/auth/password/change", `{"current_password":"wrong","new_password":"password2"}`, employeeToken, false).Code)
	require.Equal(t, 200, request("GET", "/me", "", employeeToken, false).Code)
	res = request("POST", "/auth/password/change", `{"current_password":"password1","new_password":"password2"}`, employeeToken, true)
	require.Equal(t, 204, res.Code)
	require.Len(t, res.Result().Cookies(), 1)
	require.Equal(t, -1, res.Result().Cookies()[0].MaxAge)
	for _, token := range []string{employeeToken, otherDevice} {
		require.Equal(t, 401, request("GET", "/me", "", token, false).Code)
	}
	require.Equal(t, 401, login("password1").Code)
	employeeToken = freshToken("password2")
	require.Equal(t, 200, request("GET", "/me", "", employeeToken, false).Code)

	// Close only a second application pool: don't interrupt the shared test DB.
	// Give this independent connection its own timeout. The HTTP flow above
	// can spend most of the setup deadline in bcrypt under the race detector.
	reconnectCtx, reconnectCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer reconnectCancel()
	unavailable, err := db.Connect(reconnectCtx, raw)
	require.NoError(t, err)
	defer unavailable.Close()
	svc.Users = postgres.NewUserRepository(unavailable)
	unavailable.Close()
	for _, cookie := range []bool{false, true} {
		require.Equal(t, 503, request("GET", "/me", "", ownerToken, cookie).Code)
		require.Equal(t, 503, request("PATCH", path, `{"is_active":false}`, ownerToken, cookie).Code)
	}
}
