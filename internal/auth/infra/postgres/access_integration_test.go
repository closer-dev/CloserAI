package postgres_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"closerai/internal/auth/app"
	"closerai/internal/auth/domain"
	"closerai/internal/auth/infra/postgres"
	"closerai/internal/auth/infra/security"
	"closerai/internal/kernel"
	"closerai/internal/platform/db"
)

func TestConcurrentOwnerChangesAndRevocation(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL не задан (нужна отдельная PostgreSQL с pgvector)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := db.Connect(ctx, url)
	require.NoError(t, err)
	defer pool.Close()
	require.NoError(t, db.Migrate(ctx, pool))
	repo := postgres.NewUserRepository(pool)
	svc := &app.Service{Deps: app.Deps{Users: repo, Tx: db.NewTxManager(pool), Tokens: security.NewJWT("integration-test-secret")}}
	for _, disable := range []bool{false, true} {
		t.Run(map[bool]string{false: "demote", true: "disable"}[disable], func(t *testing.T) {
			tenantID := uuid.New()
			_, err := pool.Exec(ctx, "INSERT INTO tenants (id, name) VALUES ($1, 'access test')", tenantID)
			require.NoError(t, err)
			defer func() {
				_, err := pool.Exec(context.Background(), "DELETE FROM tenants WHERE id=$1", tenantID)
				require.NoError(t, err)
			}()
			var owners [2]domain.User
			var raw [2]string
			for i := range owners {
				u, err := domain.NewUser(tenantID, uuid.NewString()+"@example.com", "Owner", kernel.RoleOwner, "test-hash")
				require.NoError(t, err)
				u, err = repo.Create(ctx, u)
				require.NoError(t, err)
				owners[i], err = repo.MarkEmailVerified(ctx, u.ID)
				require.NoError(t, err)
				raw[i], err = svc.Tokens.Issue(owners[i].Identity())
				require.NoError(t, err)
			}
			start := make(chan struct{})
			type outcome struct {
				index int
				err   error
			}
			results := make(chan outcome, 2)
			for i, owner := range owners {
				go func() {
					<-start
					cmd := app.UpdateUserCmd{Role: new(kernel.RoleOperator)}
					if disable {
						cmd = app.UpdateUserCmd{IsActive: new(false)}
					}
					_, err := svc.UpdateUser(ctx, owner.Identity(), owner.ID, cmd)
					results <- outcome{i, err}
				}()
			}
			close(start)
			var successes int
			for range owners {
				result := <-results
				if result.err != nil {
					require.ErrorIs(t, result.err, domain.ErrLastOwner)
					continue
				}
				successes++
				_, err := svc.Authenticate(ctx, raw[result.index])
				require.ErrorIs(t, err, domain.ErrInvalidSession)
			}
			require.Equal(t, 1, successes)
			count, err := repo.CountActiveOwners(ctx, tenantID)
			require.NoError(t, err)
			require.EqualValues(t, 1, count)
			for _, owner := range owners {
				u, err := repo.ByID(ctx, tenantID, owner.ID)
				require.NoError(t, err)
				if !u.IsActive || u.Role != kernel.RoleOwner {
					continue
				}
				token, err := svc.Tokens.Issue(u.Identity())
				require.NoError(t, err)
				// Concurrent revocations must both increment rather than lose an update.
				errs := make(chan error, 2)
				for range 2 {
					go func() { errs <- svc.LogoutAll(ctx, u.Identity()) }()
				}
				for range 2 {
					require.NoError(t, <-errs)
				}
				after, err := repo.ByID(ctx, tenantID, u.ID)
				require.NoError(t, err)
				require.Equal(t, u.AuthVersion+2, after.AuthVersion)
				_, err = svc.Authenticate(ctx, token)
				require.ErrorIs(t, err, domain.ErrInvalidSession)
			}
		})
	}
}
