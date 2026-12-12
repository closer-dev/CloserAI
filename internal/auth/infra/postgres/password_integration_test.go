package postgres_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"closerai/internal/auth/domain"
	"closerai/internal/auth/infra/postgres"
	"closerai/internal/kernel"
	"closerai/internal/platform/db"
)

func TestAtomicPasswordChange(t *testing.T) {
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
	tenantID := uuid.New()
	_, err = pool.Exec(ctx, "INSERT INTO tenants (id, name) VALUES ($1, 'password test')", tenantID)
	require.NoError(t, err)
	defer func() {
		_, err := pool.Exec(context.Background(), "DELETE FROM tenants WHERE id=$1", tenantID)
		require.NoError(t, err)
	}()
	repo := postgres.NewUserRepository(pool)
	u, err := domain.NewUser(tenantID, uuid.NewString()+"@example.com", "User", kernel.RoleOperator, "old-hash")
	require.NoError(t, err)
	u, err = repo.Create(ctx, u)
	require.NoError(t, err)
	require.ErrorIs(t, repo.ChangePassword(ctx, uuid.New(), u.ID, u.AuthVersion, "foreign-hash"), domain.ErrInvalidSession)
	start := make(chan struct{})
	type result struct {
		hash string
		err  error
	}
	results := make(chan result, 2)
	for _, hash := range []string{"first-hash", "second-hash"} {
		go func() {
			<-start
			results <- result{hash, repo.ChangePassword(ctx, tenantID, u.ID, u.AuthVersion, hash)}
		}()
	}
	close(start)
	var winner string
	for range 2 {
		r := <-results
		if r.err != nil {
			require.ErrorIs(t, r.err, domain.ErrInvalidSession)
		} else {
			require.Empty(t, winner)
			winner = r.hash
		}
	}
	require.NotEmpty(t, winner)
	after, err := repo.ByID(ctx, tenantID, u.ID)
	require.NoError(t, err)
	require.Equal(t, winner, after.PasswordHash)
	require.Equal(t, u.AuthVersion+1, after.AuthVersion)
	// An in-flight request cannot change a newly disabled account.
	_, err = pool.Exec(ctx, "UPDATE users SET is_active=false WHERE id=$1", u.ID)
	require.NoError(t, err)
	require.ErrorIs(t, repo.ChangePassword(ctx, tenantID, u.ID, after.AuthVersion, "disabled-hash"), domain.ErrInvalidSession)
	row, err := repo.ByID(ctx, tenantID, u.ID)
	require.NoError(t, err)
	require.Equal(t, after.PasswordHash, row.PasswordHash)
	require.Equal(t, after.AuthVersion, row.AuthVersion)
}
