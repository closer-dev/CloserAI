package postgres_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"closerai/internal/auth/api"
	"closerai/internal/auth/app"
	"closerai/internal/auth/domain"
	"closerai/internal/auth/infra/notify"
	"closerai/internal/auth/infra/postgres"
	"closerai/internal/auth/infra/security"
	"closerai/internal/kernel"
	"closerai/internal/platform/db"
	"closerai/internal/platform/mailer"
)

type resetSender struct{ messages []mailer.Message }

func (s *resetSender) Send(_ context.Context, m mailer.Message) error {
	s.messages = append(s.messages, m)
	return nil
}
func (s *resetSender) token(t *testing.T) string {
	t.Helper()
	require.NotEmpty(t, s.messages)
	return strings.Fields(s.messages[len(s.messages)-1].Text)[3]
}

func resetPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL is required (dedicated PostgreSQL with pgvector)")
	}
	pool, err := db.Connect(context.Background(), raw)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.NoError(t, db.Migrate(context.Background(), pool))
	return pool
}

func resetUser(t *testing.T, pool *pgxpool.Pool) domain.User {
	t.Helper()
	ctx := context.Background()
	tenantID := uuid.New()
	_, err := pool.Exec(ctx, "INSERT INTO tenants (id,name) VALUES ($1,'reset test')", tenantID)
	require.NoError(t, err)
	t.Cleanup(func() { _, err := pool.Exec(ctx, "DELETE FROM tenants WHERE id=$1", tenantID); require.NoError(t, err) })
	hash, err := (security.Bcrypt{}).Hash("old-password")
	require.NoError(t, err)
	u, err := domain.NewUser(tenantID, uuid.NewString()+"@example.com", "User", kernel.RoleOperator, hash)
	require.NoError(t, err)
	u, err = postgres.NewUserRepository(pool).Create(ctx, u)
	require.NoError(t, err)
	return u
}

func TestPasswordResetHTTPIntegration(t *testing.T) {
	pool := resetPool(t)
	ctx := context.Background()
	u := resetUser(t, pool)
	resets := postgres.NewPasswordResetRepository(pool)
	users := postgres.NewUserRepository(pool)
	sender := &resetSender{}
	svc, err := app.NewService(app.Deps{Users: users, Resets: resets, ResetNotifier: notify.NewEmail(sender), Hasher: security.Bcrypt{}, Tokens: security.NewJWT("reset integration")})
	require.NoError(t, err)
	oldSession, err := svc.Tokens.Issue(u.Identity())
	require.NoError(t, err)
	gin.SetMode(gin.TestMode)
	router := gin.New()
	api.NewHandler(svc, api.Config{ResetLimiter: resets}).Routes(router.Group("/api"))
	// Unique socket IP avoids collisions with previous runs' persisted counters.
	ip := fmt.Sprintf("2001:db8:%s::1", strings.ReplaceAll(uuid.NewString(), "-", "")[:4])
	request := func(route string, body any) *httptest.ResponseRecorder {
		b, err := json.Marshal(body)
		require.NoError(t, err)
		req := httptest.NewRequest("POST", "/api/auth/password/"+route, strings.NewReader(string(b)))
		req.RemoteAddr = "[" + ip + "]:1234"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	unknown := request("forgot", map[string]string{"email": uuid.NewString() + "@example.com"})
	known := request("forgot", map[string]string{"email": " " + strings.ToUpper(u.Email) + " "})
	require.Equal(t, 204, known.Code, known.Body.String())
	require.Equal(t, unknown.Code, known.Code)
	require.Equal(t, unknown.Body.String(), known.Body.String())
	require.Empty(t, known.Result().Cookies())
	token := sender.token(t)
	var hash string
	require.NoError(t, pool.QueryRow(ctx, "SELECT token_hash FROM password_resets WHERE user_id=$1", u.ID).Scan(&hash))
	require.Equal(t, app.ResetTokenHash(token), hash)
	require.NotEqual(t, token, hash)
	require.Len(t, sender.messages, 1)
	require.Equal(t, 204, request("forgot", map[string]string{"email": u.Email}).Code)
	require.Len(t, sender.messages, 1, "cooldown must not resend")
	bad := request("reset", map[string]string{"token": token, "new_password": "short"})
	require.Equal(t, 400, bad.Code)
	result := request("reset", map[string]string{"token": token, "new_password": "new-password"})
	require.Equal(t, 204, result.Code, result.Body.String())
	require.Equal(t, -1, result.Result().Cookies()[0].MaxAge)
	require.Equal(t, 400, request("reset", map[string]string{"token": token, "new_password": "another-password"}).Code)
	_, err = svc.Authenticate(ctx, oldSession)
	require.ErrorIs(t, err, domain.ErrInvalidSession)
	_, _, err = svc.Login(ctx, app.LoginCmd{Email: u.Email, Password: "old-password"})
	require.ErrorIs(t, err, domain.ErrInvalidCredentials)
	// Avoid email verification delivery on login in this focused service fixture.
	_, err = users.MarkEmailVerified(ctx, u.ID)
	require.NoError(t, err)
	_, _, err = svc.Login(ctx, app.LoginCmd{Email: u.Email, Password: "new-password"})
	require.NoError(t, err)
	after, err := users.ByID(ctx, u.TenantID, u.ID)
	require.NoError(t, err)
	require.Equal(t, u.AuthVersion+1, after.AuthVersion)
}

func TestPasswordResetAtomicity(t *testing.T) {
	pool := resetPool(t)
	ctx := context.Background()
	repo := postgres.NewPasswordResetRepository(pool)
	for _, scenario := range []string{"expired", "disabled", "revoked", "password changed", "reissued", "concurrent", "rollback"} {
		t.Run(scenario, func(t *testing.T) {
			u := resetUser(t, pool)
			token := app.ResetTokenHash(uuid.NewString())
			issued, err := repo.Issue(ctx, u, token)
			require.NoError(t, err)
			require.True(t, issued)
			issued, err = repo.Issue(ctx, u, "cooldown")
			require.NoError(t, err)
			require.False(t, issued)
			switch scenario {
			case "expired":
				_, err = pool.Exec(ctx, "UPDATE password_resets SET expires_at=clock_timestamp() WHERE user_id=$1", u.ID)
			case "disabled":
				_, err = pool.Exec(ctx, "UPDATE users SET is_active=false WHERE id=$1", u.ID)
			case "revoked":
				err = postgres.NewUserRepository(pool).RevokeSessions(ctx, u.TenantID, u.ID)
			case "password changed":
				err = postgres.NewUserRepository(pool).ChangePassword(ctx, u.TenantID, u.ID, u.AuthVersion, "changed-hash")
			case "reissued":
				_, err = pool.Exec(ctx, "UPDATE password_resets SET issued_at=clock_timestamp()-interval '61 seconds' WHERE user_id=$1", u.ID)
				require.NoError(t, err)
				issued, err = repo.Issue(ctx, u, "replacement")
				require.NoError(t, err)
				require.True(t, issued)
			case "concurrent":
				start := make(chan struct{})
				results := make(chan error, 2)
				for range 2 {
					go func() { <-start; results <- repo.Reset(ctx, token, "winner-hash") }()
				}
				close(start)
				wins := 0
				for range 2 {
					if err := <-results; err == nil {
						wins++
					} else {
						require.ErrorIs(t, err, domain.ErrInvalidResetToken)
					}
				}
				require.Equal(t, 1, wins)
				after, err := postgres.NewUserRepository(pool).ByID(ctx, u.TenantID, u.ID)
				require.NoError(t, err)
				require.Equal(t, u.AuthVersion+1, after.AuthVersion)
				require.Equal(t, "winner-hash", after.PasswordHash)
				require.ErrorIs(t, repo.Reset(ctx, token, "loser-hash"), domain.ErrInvalidResetToken)
				return
			case "rollback":
				// NULL violates users.password_hash NOT NULL after the token update.
				// Exercise the real transaction with an update failure via a trigger.
				fn := "reset_fail_" + strings.ReplaceAll(u.ID.String(), "-", "")
				_, err = pool.Exec(ctx, fmt.Sprintf(`CREATE FUNCTION %s() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.id='%s'::uuid THEN RAISE EXCEPTION 'test reset failure'; END IF; RETURN NEW; END $$`, fn, u.ID))
				require.NoError(t, err)
				_, err = pool.Exec(ctx, fmt.Sprintf(`CREATE TRIGGER %s BEFORE UPDATE ON users FOR EACH ROW EXECUTE FUNCTION %s()`, fn, fn))
				require.NoError(t, err)
				t.Cleanup(func() {
					_, e := pool.Exec(ctx, fmt.Sprintf("DROP TRIGGER %s ON users; DROP FUNCTION %s()", fn, fn))
					require.NoError(t, e)
				})
				require.Error(t, repo.Reset(ctx, token, "must-rollback"))
				var unused bool
				require.NoError(t, pool.QueryRow(ctx, "SELECT used_at IS NULL FROM password_resets WHERE user_id=$1", u.ID).Scan(&unused))
				require.True(t, unused)
				after, err := postgres.NewUserRepository(pool).ByID(ctx, u.TenantID, u.ID)
				require.NoError(t, err)
				require.Equal(t, u.PasswordHash, after.PasswordHash)
				require.Equal(t, u.AuthVersion, after.AuthVersion)
				return
			}
			require.NoError(t, err)
			require.ErrorIs(t, repo.Reset(ctx, token, "rejected-hash"), domain.ErrInvalidResetToken)
			after, err := postgres.NewUserRepository(pool).ByID(ctx, u.TenantID, u.ID)
			require.NoError(t, err)
			require.Equal(t, scenario != "disabled", after.IsActive)
			require.NotEqual(t, "rejected-hash", after.PasswordHash)
			if scenario == "reissued" {
				require.NoError(t, repo.Reset(ctx, "replacement", "accepted-hash"))
			}
		})
	}
}

func TestPasswordResetPersistedLimits(t *testing.T) {
	pool := resetPool(t)
	ctx := context.Background()
	key := app.ResetTokenHash(uuid.NewString())
	t.Cleanup(func() {
		_, err := pool.Exec(ctx, "DELETE FROM password_reset_limits WHERE key=$1", key)
		require.NoError(t, err)
	})
	var allowed atomic.Int32
	results := make(chan error, 20)
	start := make(chan struct{})
	for range 20 {
		go func() {
			<-start
			wait, err := postgres.NewPasswordResetRepository(pool).Allow(ctx, key, 3, time.Minute)
			if err == nil && wait == 0 {
				allowed.Add(1)
			}
			results <- err
		}()
	}
	close(start)
	for range 20 {
		require.NoError(t, <-results)
	}
	require.EqualValues(t, 3, allowed.Load())
	// Recreating the adapter cannot reset the persisted window.
	wait, err := postgres.NewPasswordResetRepository(pool).Allow(ctx, key, 3, time.Minute)
	require.NoError(t, err)
	require.Positive(t, wait)
	_, err = pool.Exec(ctx, "UPDATE password_reset_limits SET expires_at=clock_timestamp()-interval '1 second' WHERE key=$1", key)
	require.NoError(t, err)
	wait, err = postgres.NewPasswordResetRepository(pool).Allow(ctx, key, 3, time.Minute)
	require.NoError(t, err)
	require.Zero(t, wait)
}
