package verdict

import (
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"

	"closerai/internal/kernel"
	"closerai/internal/platform/db"
	"closerai/internal/platform/limits"
	"closerai/internal/platform/llm"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

type historyFunc func(context.Context, uuid.UUID, uuid.UUID) (string, error)

func (f historyFunc) VerdictHistory(c context.Context, t, i uuid.UUID) (string, error) {
	return f(c, t, i)
}
func fixture(t *testing.T) (*pgxpool.Pool, Task) {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	require.Contains(t, url, "test")
	ctx := context.Background()
	pool, err := db.Connect(ctx, url)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.NoError(t, db.Migrate(ctx, pool))
	var task Task
	task.TenantID = uuid.New()
	bot, cust := uuid.New(), uuid.New()
	task.ConversationID = uuid.New()
	_, err = pool.Exec(ctx, `INSERT INTO tenants(id,name) VALUES($1,'verdict test')`, task.TenantID)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, e := pool.Exec(context.Background(), `DELETE FROM tenants WHERE id=$1`, task.TenantID)
		require.NoError(t, e)
	})
	_, err = pool.Exec(ctx, `INSERT INTO bots(id,tenant_id,tg_bot_id,username,token_enc,webhook_secret) VALUES($1,$2,$3,'verdict_test','\x00','test')`, bot, task.TenantID, int64(uuid.New().ID()))
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO customers(id,tenant_id,tg_user_id) VALUES($1,$2,42)`, cust, task.TenantID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO conversations(id,tenant_id,bot_id,customer_id,status,closed_at) VALUES($1,$2,$3,$4,'closed',now())`, task.ConversationID, task.TenantID, bot, cust)
	require.NoError(t, err)
	return pool, task
}
func TestVerdictPersistence(t *testing.T) {
	pool, task := fixture(t)
	ctx := context.Background()
	var calls atomic.Int32
	s := &Service{Pool: pool, History: historyFunc(func(_ context.Context, tenant, id uuid.UUID) (string, error) {
		require.Equal(t, task.TenantID, tenant)
		require.Equal(t, task.ConversationID, id)
		return "[]", nil
	}), Model: llm.Fake{ChatFunc: func(_ context.Context, m []llm.Message, o llm.ChatOptions) (string, error) {
		calls.Add(1)
		require.NotNil(t, o.JSONSchema)
		require.Equal(t, 1024, o.MaxTokens)
		return valid, nil
	}}}
	tasks, err := s.Discover(ctx)
	require.NoError(t, err)
	require.Contains(t, tasks, task)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); errs <- s.Process(ctx, task) }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	require.EqualValues(t, 1, calls.Load())
	state, err := s.Get(ctx, task.TenantID, task.ConversationID)
	require.NoError(t, err)
	require.Equal(t, "succeeded", state.Status)
	require.NotNil(t, state.Result)
	restarted := *s
	require.NoError(t, restarted.Process(ctx, task))
	require.EqualValues(t, 1, calls.Load())
	_, err = s.Get(ctx, uuid.New(), task.ConversationID)
	require.Error(t, err)
	require.NoError(t, s.Process(ctx, Task{uuid.New(), task.ConversationID}))
	require.EqualValues(t, 1, calls.Load())
	var n int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM verdicts WHERE conversation_id=$1`, task.ConversationID).Scan(&n))
	require.Equal(t, 1, n)
}
func TestVerdictFailures(t *testing.T) {
	for _, mode := range []string{"invalid", "exhausted", "recover", "budget", "large", "crash"} {
		t.Run(mode, func(t *testing.T) {
			pool, task := fixture(t)
			ctx := context.Background()
			var calls int
			s := &Service{Pool: pool, History: historyFunc(func(context.Context, uuid.UUID, uuid.UUID) (string, error) {
				if mode == "large" {
					return "", kernel.ErrTranscriptTooLarge
				}
				return "[]", nil
			})}
			model := llm.Fake{ChatFunc: func(context.Context, []llm.Message, llm.ChatOptions) (string, error) {
				calls++
				switch mode {
				case "invalid":
					return `{}`, nil
				case "exhausted":
					return "", errors.New("secret provider error")
				case "recover":
					if calls < 2 {
						return "", llm.ErrUnavailable
					}
				}
				return valid, nil
			}}
			s.Model = model
			if mode == "budget" {
				s.Model = limits.Provider{Provider: model, Store: &limits.Store{Pool: pool, DailyBudget: 1, GlobalConcurrent: 4, TenantConcurrent: 2}}
			}
			if mode == "crash" {
				_, err := s.Discover(ctx)
				require.NoError(t, err)
				_, err = pool.Exec(ctx, `UPDATE verdict_processing SET status='running',attempts=3,updated_at=now()-interval '11 minutes' WHERE conversation_id=$1`, task.ConversationID)
				require.NoError(t, err)
				_, err = s.Discover(ctx)
				require.NoError(t, err)
			} else {
				for i := 0; i < 3; i++ {
					require.NoError(t, s.Process(ctx, task))
					_, err := pool.Exec(ctx, `UPDATE verdict_processing SET next_attempt_at=now() WHERE conversation_id=$1`, task.ConversationID)
					require.NoError(t, err)
				}
			}
			state, err := s.Get(ctx, task.TenantID, task.ConversationID)
			require.NoError(t, err)
			if mode == "recover" {
				require.Equal(t, "succeeded", state.Status)
				require.Equal(t, 2, calls)
				return
			}
			require.Equal(t, "failed", state.Status)
			require.Nil(t, state.Result)
			require.NotContains(t, state.ErrorCode, "secret")
			switch mode {
			case "invalid":
				require.Equal(t, "invalid_result", state.ErrorCode)
				require.Equal(t, 1, calls)
			case "exhausted":
				require.Equal(t, 3, calls)
				require.Equal(t, 3, state.Attempts)
			case "budget", "large", "crash":
				require.Zero(t, calls)
			}
			require.NoError(t, s.Process(ctx, task))
			fresh, err := s.Get(ctx, task.TenantID, task.ConversationID)
			require.NoError(t, err)
			require.Equal(t, state, fresh)
			var status string
			require.NoError(t, pool.QueryRow(ctx, `SELECT status FROM conversations WHERE id=$1`, task.ConversationID).Scan(&status))
			require.Equal(t, "closed", status)
		})
	}
}
func TestVerdictInterruptedRecovery(t *testing.T) {
	pool, task := fixture(t)
	ctx := context.Background()
	s := &Service{Pool: pool, History: historyFunc(func(context.Context, uuid.UUID, uuid.UUID) (string, error) { return "[]", nil }), Model: llm.Fake{ChatFunc: func(context.Context, []llm.Message, llm.ChatOptions) (string, error) { return valid, nil }}}
	_, err := s.Discover(ctx)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE verdict_processing SET status='running',attempts=1,updated_at=now()-interval '11 minutes' WHERE conversation_id=$1`, task.ConversationID)
	require.NoError(t, err)
	tasks, err := s.Discover(ctx)
	require.NoError(t, err)
	require.Contains(t, tasks, task)
	require.NoError(t, s.Process(ctx, task))
	state, err := s.Get(ctx, task.TenantID, task.ConversationID)
	require.NoError(t, err)
	require.Equal(t, "succeeded", state.Status)
	require.Equal(t, 2, state.Attempts)
}

func TestVerdictLeaseFencing(t *testing.T) {
	pool, task := fixture(t)
	ctx := context.Background()
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	s := &Service{Pool: pool, History: historyFunc(func(context.Context, uuid.UUID, uuid.UUID) (string, error) { return "[]", nil }), Model: llm.Fake{ChatFunc: func(context.Context, []llm.Message, llm.ChatOptions) (string, error) {
		if calls.Add(1) == 1 {
			close(entered)
			<-release
			return valid, nil
		}
		return `{"resolved":false,"category":"новый результат","sentiment":"negative","summary":"Требуется помощь","needs_followup":true}`, nil
	}}}
	done := make(chan error, 1)
	go func() { done <- s.Process(ctx, task) }()
	<-entered
	_, err := pool.Exec(ctx, `UPDATE verdict_processing SET updated_at=now()-interval '11 minutes' WHERE conversation_id=$1`, task.ConversationID)
	require.NoError(t, err)
	_, err = s.Discover(ctx)
	require.NoError(t, err)
	require.NoError(t, s.Process(ctx, task))
	close(release)
	require.NoError(t, <-done)
	state, err := s.Get(ctx, task.TenantID, task.ConversationID)
	require.NoError(t, err)
	require.Equal(t, "succeeded", state.Status)
	require.Equal(t, 2, state.Attempts)
	require.Equal(t, "новый результат", state.Result.Category)
}
