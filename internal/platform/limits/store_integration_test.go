package limits

import (
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"closerai/internal/kernel"
	"closerai/internal/platform/db"
	"closerai/internal/platform/llm"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type model struct {
	call  func(context.Context, llm.ChatOptions) (string, error)
	calls atomic.Int32
}

func (m *model) Chat(ctx context.Context, _ []llm.Message, o llm.ChatOptions) (string, error) {
	m.calls.Add(1)
	return m.call(ctx, o)
}
func (*model) Embed(context.Context, []string) ([][]float32, error) { return nil, nil }

func TestResourceLimitsAcceptance(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL is required")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, raw)
	require.NoError(t, err)
	require.NoError(t, db.Migrate(ctx, pool))
	tenant := func() uuid.UUID {
		id := uuid.New()
		_, err := pool.Exec(ctx, "INSERT INTO tenants(id,name) VALUES($1,'limits acceptance')", id)
		require.NoError(t, err)
		t.Cleanup(func() { _, err := pool.Exec(ctx, "DELETE FROM tenants WHERE id=$1", id); require.NoError(t, err) })
		return id
	}
	// Cleanup needs a live pool; register it before tenant cleanup callbacks.
	t.Cleanup(pool.Close)
	a, b := tenant(), tenant()
	store := &Store{Pool: pool, DailyBudget: 3000, GlobalConcurrent: 3, TenantConcurrent: 2}
	spent := func(id uuid.UUID) int64 {
		var n int64
		require.NoError(t, pool.QueryRow(ctx, "SELECT COALESCE(sum(spent),0)::bigint FROM generation_budgets WHERE tenant_id=$1", id).Scan(&n))
		return n
	}
	t.Run("atomic rate counters persist across instances", func(t *testing.T) {
		key := uuid.NewString()
		var accepted atomic.Int32
		var failures atomic.Int32
		var wg sync.WaitGroup
		for i := 0; i < 30; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				other := *store
				wait, err := other.Allow(ctx, key, 7, time.Minute)
				if err != nil {
					failures.Add(1)
				} else if wait == 0 {
					accepted.Add(1)
				}
			}()
		}
		wg.Wait()
		require.Zero(t, failures.Load())
		require.EqualValues(t, 7, accepted.Load())
		wait, err := (&Store{Pool: pool}).Allow(ctx, key, 7, time.Minute)
		require.NoError(t, err)
		require.Positive(t, wait)
	})
	t.Run("tenant and global concurrency", func(t *testing.T) {
		c1, _, err := store.reserve(ctx, a, 1)
		require.NoError(t, err)
		c2, _, err := store.reserve(ctx, a, 1)
		require.NoError(t, err)
		_, _, err = store.reserve(ctx, a, 1)
		var denied *Exceeded
		require.ErrorAs(t, err, &denied)
		c3, _, err := store.reserve(ctx, b, 1)
		require.NoError(t, err)
		_, _, err = store.reserve(ctx, b, 1)
		require.ErrorAs(t, err, &denied)
		release(c1)
		release(c2)
		release(c3)
		// Reopening a store releases slots but does not refund its reserved spend.
		other := *store
		c4, _, err := other.reserve(ctx, b, 1)
		require.NoError(t, err)
		release(c4)
		require.EqualValues(t, 2, spent(a))
		require.EqualValues(t, 2, spent(b))
	})
	t.Run("budget races cannot exceed quota", func(t *testing.T) {
		id := tenant()
		other := *store
		other.DailyBudget = 100
		other.GlobalConcurrent = 16
		other.TenantConcurrent = 16
		var wg sync.WaitGroup
		var accepted atomic.Int32
		var failures atomic.Int32
		for i := 0; i < 16; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				conn, _, err := other.reserve(ctx, id, 60)
				if err == nil {
					accepted.Add(1)
					release(conn)
				} else {
					var denied *Exceeded
					if !errors.As(err, &denied) {
						failures.Add(1)
					}
				}
			}()
		}
		wg.Wait()
		require.Zero(t, failures.Load())
		require.EqualValues(t, 1, accepted.Load())
		require.EqualValues(t, 60, spent(id))
	})
	t.Run("usage reconciliation conservative failures and no call beyond budget", func(t *testing.T) {
		id := tenant()
		callCtx := WithTenant(ctx, id)
		fake := &model{call: func(_ context.Context, o llm.ChatOptions) (string, error) {
			o.OnUsage(kernel.TokenUsage{Prompt: 10, Completion: 10, Total: 20})
			return "ok", nil
		}}
		p := Provider{Provider: fake, Store: store}
		opts := llm.ChatOptions{MaxTokens: 450}
		_, err := p.Chat(callCtx, nil, opts)
		require.NoError(t, err)
		require.EqualValues(t, 20, spent(id))
		// Missing usage retains the entire reservation, even when returning success.
		fake.call = func(context.Context, llm.ChatOptions) (string, error) { return "ok", nil }
		_, err = p.Chat(callCtx, nil, opts)
		require.NoError(t, err)
		require.EqualValues(t, 1494, spent(id))
		// A cancelled upstream call still costs its reserve (including reported usage).
		fake.call = func(_ context.Context, o llm.ChatOptions) (string, error) {
			o.OnUsage(kernel.TokenUsage{Total: 1})
			return "", context.Canceled
		}
		_, err = p.Chat(callCtx, nil, opts)
		require.ErrorIs(t, err, context.Canceled)
		require.EqualValues(t, 2968, spent(id))
		before := fake.calls.Load()
		_, err = p.Chat(callCtx, nil, opts)
		var denied *Exceeded
		require.ErrorAs(t, err, &denied)
		require.Equal(t, before, fake.calls.Load())
		// A different company can still generate.
		_, err = p.Chat(WithTenant(ctx, tenant()), nil, opts)
		require.ErrorIs(t, err, context.Canceled)
	})
	t.Run("crashed session releases capacity but retains budget", func(t *testing.T) {
		id := tenant()
		other := *store
		other.TenantConcurrent = 1
		conn, _, err := other.reserve(ctx, id, 100)
		require.NoError(t, err)
		// Terminate only our own isolated test session, simulating a process crash.
		var killed bool
		require.NoError(t, pool.QueryRow(ctx, "SELECT pg_terminate_backend($1)", conn.PgConn().PID()).Scan(&killed))
		require.True(t, killed)
		release(conn)
		restartedPool, err := db.Connect(ctx, raw)
		require.NoError(t, err)
		defer restartedPool.Close()
		restarted := other
		restarted.Pool = restartedPool
		conn, _, err = restarted.reserve(ctx, id, 100)
		require.NoError(t, err)
		release(conn)
		require.EqualValues(t, 200, spent(id))
	})
	t.Run("cancelled caller does not refund reservation", func(t *testing.T) {
		id := tenant()
		callCtx, cancel := context.WithCancel(WithTenant(ctx, id))
		defer cancel()
		fake := &model{call: func(_ context.Context, o llm.ChatOptions) (string, error) {
			cancel()
			o.OnUsage(kernel.TokenUsage{Total: 1})
			return "", context.Canceled
		}}
		p := Provider{Provider: fake, Store: store}
		_, err := p.Chat(callCtx, nil, llm.ChatOptions{MaxTokens: 450})
		require.ErrorIs(t, err, context.Canceled)
		require.EqualValues(t, 1474, spent(id))
	})
	t.Run("reported overrun is charged even on provider error", func(t *testing.T) {
		id := tenant()
		fake := &model{call: func(_ context.Context, o llm.ChatOptions) (string, error) {
			o.OnUsage(kernel.TokenUsage{Total: 4000})
			return "", llm.ErrUnavailable
		}}
		p := Provider{Provider: fake, Store: store}
		_, err := p.Chat(WithTenant(ctx, id), nil, llm.ChatOptions{MaxTokens: 450})
		require.ErrorIs(t, err, llm.ErrUnavailable)
		require.EqualValues(t, 4000, spent(id))
		_, err = p.Chat(WithTenant(ctx, id), nil, llm.ChatOptions{MaxTokens: 450})
		var denied *Exceeded
		require.ErrorAs(t, err, &denied)
		require.EqualValues(t, 1, fake.calls.Load())
	})
	t.Run("cleanup bounds history", func(t *testing.T) {
		key := uuid.NewString()
		_, err := pool.Exec(ctx, "INSERT INTO resource_limits VALUES($1,1,clock_timestamp()-interval '1 day')", key)
		require.NoError(t, err)
		_, err = pool.Exec(ctx, "INSERT INTO generation_budgets VALUES($1,current_date-40,1)", a)
		require.NoError(t, err)
		require.NoError(t, store.Cleanup(ctx))
		var count int
		require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM resource_limits WHERE key=$1", key).Scan(&count))
		require.Zero(t, count)
		require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM generation_budgets WHERE tenant_id=$1 AND day<current_date-31", a).Scan(&count))
		require.Zero(t, count)
	})
}
