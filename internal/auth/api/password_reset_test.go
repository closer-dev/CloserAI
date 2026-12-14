package api_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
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

type resetLimits struct {
	counts map[string]int
	err    error
}

func (l *resetLimits) Allow(_ context.Context, key string, limit int, _ time.Duration) (time.Duration, error) {
	if l.err != nil {
		return 0, l.err
	}
	l.counts[key]++
	if l.counts[key] > limit {
		return 1500 * time.Millisecond, nil
	}
	return 0, nil
}

func TestResetHTTPLimitsAndValidation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	limits := &resetLimits{counts: map[string]int{}}
	router := gin.New()
	// Invalid input is rejected before use-case dependencies are needed.
	api.NewHandler(&app.Service{}, api.Config{ResetLimiter: limits}).Routes(router.Group("/api"))
	request := func(route, body, ip, forwarded string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/auth/password/"+route, strings.NewReader(body))
		req.RemoteAddr = ip + ":1234"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Forwarded-For", forwarded)
		req.Header.Set("X-Real-IP", forwarded)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	for i := 0; i < 10; i++ {
		r := request("forgot", `{`, "192.0.2.1", fmt.Sprintf("198.51.100.%d", i))
		require.Equal(t, 400, r.Code)
	}
	r := request("forgot", `{`, "192.0.2.1", "203.0.113.1")
	require.Equal(t, 429, r.Code, "forged forwarding headers cannot reset IP limits")
	require.Equal(t, "2", r.Header().Get("Retry-After"))
	for _, route := range []string{"forgot", "reset"} {
		for _, body := range []string{`{}`, `{"email":"invalid"}`, `{"token":"123456","new_password":"new-password"}`, `{"email":"` + strings.Repeat("a", 5000) + `"}`} {
			require.Equal(t, 400, request(route, body, "192.0.2.2", "").Code)
		}
	}
	limits.err = errors.New("database unavailable")
	require.Equal(t, 503, request("reset", `{}`, "192.0.2.3", "").Code)
}

func TestResetRecipientLimitsNormalizeBeforeLookup(t *testing.T) {
	gin.SetMode(gin.TestMode)
	limits := &resetLimits{counts: map[string]int{}}
	key := app.ResetTokenHash("forgot:email:user@example.com")
	limits.counts[key] = 3
	router := gin.New()
	api.NewHandler(&app.Service{}, api.Config{ResetLimiter: limits}).Routes(router.Group("/api"))
	req := httptest.NewRequest("POST", "/api/auth/password/forgot", strings.NewReader(`{"email":" User@EXAMPLE.com "}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, 429, rec.Code)
	require.Equal(t, 4, limits.counts[key])
	token := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	limits.counts[app.ResetTokenHash("reset:token:"+token)] = 5
	req = httptest.NewRequest("POST", "/api/auth/password/reset", strings.NewReader(`{"token":"`+token+`","new_password":"new-password"}`))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, 429, rec.Code)
	require.Equal(t, "2", rec.Header().Get("Retry-After"))
}

type resetRepository struct {
	hash  string
	user  domain.User
	users *users
	err   error
}

func (u *users) ByEmail(_ context.Context, email string) (domain.User, error) {
	if u.err != nil {
		return domain.User{}, u.err
	}
	for _, row := range u.rows {
		if row.Email == email {
			return row, nil
		}
	}
	return domain.User{}, domain.ErrUserNotFound
}

func (r *resetRepository) Issue(_ context.Context, u domain.User, hash string) (bool, error) {
	r.hash, r.user = hash, u
	return true, r.err
}
func (r *resetRepository) Reset(ctx context.Context, hash, password string) error {
	if hash != r.hash || r.hash == "" {
		return domain.ErrInvalidResetToken
	}
	if err := r.users.ChangePassword(ctx, r.user.TenantID, r.user.ID, r.user.AuthVersion, password); err != nil {
		return domain.ErrInvalidResetToken
	}
	r.hash = ""
	return nil
}

type resetNotifier struct {
	token string
	err   error
}

func (n *resetNotifier) SendPasswordReset(_ context.Context, _ domain.User, token string) error {
	n.token = token
	return n.err
}

func TestPasswordResetHTTPContract(t *testing.T) {
	gin.SetMode(gin.TestMode)
	hasher := security.Bcrypt{}
	hash, err := hasher.Hash("old-password")
	require.NoError(t, err)
	u := domain.User{ID: uuid.New(), TenantID: uuid.New(), Email: "user@example.com", Role: kernel.RoleOwner, IsActive: true, PasswordHash: hash}
	userRepo := &users{rows: map[uuid.UUID]domain.User{u.ID: u}}
	store := &resetRepository{users: userRepo}
	notifier := &resetNotifier{}
	svc, err := app.NewService(app.Deps{Users: userRepo, Resets: store, ResetNotifier: notifier, Hasher: hasher, Tokens: security.NewJWT("reset test")})
	require.NoError(t, err)
	session, err := svc.Tokens.Issue(u.Identity())
	require.NoError(t, err)
	limits := &resetLimits{counts: map[string]int{}}
	router := gin.New()
	api.NewHandler(svc, api.Config{ResetLimiter: limits}).Routes(router.Group("/api"))
	request := func(route string, body map[string]string) *httptest.ResponseRecorder {
		data, err := json.Marshal(body)
		require.NoError(t, err)
		req := httptest.NewRequest("POST", "/api/auth/password/"+route, strings.NewReader(string(data)))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	unknown := request("forgot", map[string]string{"email": "unknown@example.com"})
	disabledUser := u
	disabledUser.ID, disabledUser.Email, disabledUser.IsActive = uuid.New(), "disabled@example.com", false
	userRepo.rows[disabledUser.ID] = disabledUser
	disabled := request("forgot", map[string]string{"email": disabledUser.Email})
	require.Empty(t, notifier.token)
	require.Equal(t, unknown.Code, disabled.Code)
	require.Equal(t, unknown.Body.String(), disabled.Body.String())
	known := request("forgot", map[string]string{"email": u.Email})
	require.Equal(t, 204, known.Code)
	require.Equal(t, unknown.Code, known.Code)
	require.Equal(t, unknown.Body.String(), known.Body.String())
	require.Empty(t, known.Result().Cookies())
	token := notifier.token
	require.Len(t, token, 43)
	require.Equal(t, app.ResetTokenHash(token), store.hash)
	result := request("reset", map[string]string{"token": token, "new_password": "new-password"})
	require.Equal(t, 204, result.Code, result.Body.String())
	require.Equal(t, -1, result.Result().Cookies()[0].MaxAge)
	require.True(t, hasher.Matches(userRepo.rows[u.ID].PasswordHash, "new-password"))
	_, err = svc.Authenticate(context.Background(), session)
	require.ErrorIs(t, err, domain.ErrInvalidSession)
	require.Equal(t, 400, request("reset", map[string]string{"token": token, "new_password": "another-password"}).Code)
	// Canonical-looking but unknown tokens get the same invalid-token response.
	other := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	require.Equal(t, 400, request("reset", map[string]string{"token": other, "new_password": "another-password"}).Code)
	// Write failures and sender failures retain the neutral forgot response.
	store.err = errors.New("write failed")
	require.Equal(t, 204, request("forgot", map[string]string{"email": u.Email}).Code)
	store.err = nil
	notifier.err = errors.New("mail failed")
	require.Equal(t, 204, request("forgot", map[string]string{"email": u.Email}).Code)
}
