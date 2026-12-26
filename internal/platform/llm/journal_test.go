package llm

import (
	"context"
	"errors"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"closerai/internal/kernel"
	"closerai/internal/platform/db"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestJournal(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, url)
	require.NoError(t, err)
	defer pool.Close()
	require.NoError(t, db.Migrate(ctx, pool))
	model := uuid.NewString()
	var tenant uuid.UUID
	require.NoError(t, pool.QueryRow(ctx, "INSERT INTO tenants(name) VALUES('journal fixture') RETURNING id").Scan(&tenant))
	defer pool.Exec(ctx, "DELETE FROM tenants WHERE id=$1", tenant)
	_, err = pool.Exec(ctx, "INSERT INTO model_rates(provider,model,effective,currency,input_million,output_million,markup_bps) VALUES('fixture',$1,now(),'RUB',40,120,2000)", model)
	require.NoError(t, err)
	defer pool.Exec(ctx, "DELETE FROM model_rates WHERE model=$1", model)
	defer pool.Exec(ctx, "DELETE FROM model_attempts WHERE model=$1", model)
	var calls atomic.Int32
	cancelCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	local := Journal{Vendor: "fixture", Model: model, Pool: pool, Provider: Fake{ChatFunc: func(ctx context.Context, m []Message, o ChatOptions) (string, error) {
		calls.Add(1)
		if len(m) == 2 {
			return "", context.DeadlineExceeded
		}
		o.OnUsage(kernel.TokenUsage{Prompt: 1000, Completion: 200, Total: 1200})
		if len(m) == 3 {
			cancel()
			return "", ctx.Err()
		}
		if len(m) == 1 {
			return "", errors.New("incomplete")
		}
		return "two parts", nil
	}}}
	invoke := func(p Purpose, k, n int) {
		_, err := local.Chat(WithOperation(ctx, tenant, uuid.Nil, p, k), make([]Message, n), ChatOptions{})
		if n == 0 {
			require.NoError(t, err)
		} else {
			require.Error(t, err)
		}
	}
	for i, p := range []Purpose{Series, Before, After, Translation} {
		invoke(p, i, 0)
	}
	require.EqualValues(t, 4, calls.Load())
	var count, unknown, billed int
	var cost, markup, estimate string
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(DISTINCT purpose),count(estimate) FROM model_attempts WHERE model=$1`, model).Scan(&count, &billed))
	require.Equal(t, 4, count)
	require.Equal(t, 2, billed)
	invoke(Series, 0, 0)
	invoke(Chat, 5, 1)
	invoke(Chat, 6, 2)
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(cost),count(*) FILTER(WHERE total_tokens IS NULL),count(estimate) FROM model_attempts WHERE model=$1`, model).Scan(&count, &unknown, &billed))
	require.Equal(t, 6, count)
	require.Equal(t, 1, unknown)
	require.Equal(t, 2, billed)
	require.NoError(t, pool.QueryRow(ctx, `SELECT round(sum(cost),2)::text,round(sum(estimate-cost),2)::text,round(sum(estimate),2)::text
 FROM (SELECT cost,estimate FROM model_attempts WHERE model=$1 AND estimate IS NOT NULL LIMIT 1) charge CROSS JOIN generate_series(1,10800)`, model).Scan(&cost, &markup, &estimate))
	require.Equal(t, "691.20", cost)
	require.Equal(t, "138.24", markup)
	require.Equal(t, "829.44", estimate)
	var remainder, withPlan string
	require.NoError(t, pool.QueryRow(ctx, "SELECT (1000-$1::numeric)::text,(17900+$1::numeric)::text", estimate).Scan(&remainder, &withPlan))
	require.Equal(t, "170.56", remainder)
	require.Equal(t, "18729.44", withPlan)
	_, err = local.Chat(WithOperation(cancelCtx, tenant, uuid.Nil, Chat, 7), make([]Message, 3), ChatOptions{})
	require.ErrorIs(t, err, context.Canceled)
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM model_attempts WHERE model=$1 AND state='cancelled' AND total_tokens=1200 AND estimate IS NULL AND cost=0.064`, model).Scan(&count))
	require.Equal(t, 1, count)

	// A total alone cannot be split between rates. A later rate must not
	// reprice earlier attempts, even if the model alias stays the same.
	local.Provider = Fake{ChatFunc: func(_ context.Context, _ []Message, o ChatOptions) (string, error) {
		o.OnResponse("test-request", model)
		o.OnUsage(kernel.TokenUsage{Total: 1200})
		return "ok", nil
	}}
	invoke(Chat, 8, 0)
	_, err = pool.Exec(ctx, `INSERT INTO model_rates(provider,model,effective,currency,input_million,output_million,markup_bps)
 VALUES('fixture',$1,clock_timestamp(),'RUB',100,100,0)`, model)
	require.NoError(t, err)
	invoke(Chat, 9, 0)
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FILTER(WHERE cost IS NULL),count(*) FILTER(WHERE cost=0.12)
 FROM model_attempts WHERE model=$1 AND request_id='test-request' AND input_tokens IS NULL AND total_tokens=1200`, model).Scan(&unknown, &count))
	require.Equal(t, 1, unknown)
	require.Equal(t, 1, count)
}

func TestBackupConsent(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, url)
	require.NoError(t, err)
	defer pool.Close()
	require.NoError(t, db.Migrate(ctx, pool))
	var tenant, bot uuid.UUID
	require.NoError(t, pool.QueryRow(ctx, "INSERT INTO tenants(name) VALUES('reserve test') RETURNING id").Scan(&tenant))
	defer pool.Exec(ctx, "DELETE FROM tenants WHERE id=$1", tenant)
	require.NoError(t, pool.QueryRow(ctx, "INSERT INTO bots(tenant_id,tg_bot_id,username,token_enc,webhook_secret) VALUES($1,951753123,'reserve','test','reserve') RETURNING id", tenant).Scan(&bot))
	defer pool.Exec(ctx, "DELETE FROM model_attempts WHERE bot_id=$1", bot)
	var n int
	backup := Journal{Vendor: "fixture", Model: "reserve", Pool: pool, Provider: Fake{ChatFunc: func(context.Context, []Message, ChatOptions) (string, error) { n++; return "one", nil }}}
	for _, tc := range []struct {
		name    string
		purpose Purpose
		failure error
		consent int
		want    bool
	}{
		{"ok", Chat, nil, 2, false}, {"refusal", Chat, ErrUnavailable, 2, false}, {"opt out", Chat, ErrTemporary, 0, false},
		{"withdrawn", Chat, ErrTemporary, 1, false}, {"personal", Personal, ErrTemporary, 2, false},
		{"assistant", "assist", ErrTemporary, 2, true}, {"temporary", Chat, ErrTemporary, 2, true}, {"timeout", Sandbox, context.DeadlineExceeded, 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n = 0
			left := tc.consent
			primary := Journal{Pool: pool, Vendor: "fixture", Model: "base", Backup: &backup, PrimaryTimeout: 200 * time.Millisecond,
				Approved: func(_ context.Context, a, b uuid.UUID) bool { left--; return left >= 0 && a == tenant && b == bot },
				Provider: Fake{ChatFunc: func(ctx context.Context, _ []Message, _ ChatOptions) (string, error) {
					if tc.failure == context.DeadlineExceeded {
						<-ctx.Done()
						return "", ctx.Err()
					}
					return "primary", tc.failure
				}}}
			text, err := primary.Chat(WithOperation(ctx, tenant, bot, tc.purpose, tc.name), nil, ChatOptions{})
			if tc.want {
				require.NoError(t, err)
				require.Equal(t, "one", text)
				require.Equal(t, 1, n)
			} else {
				require.ErrorIs(t, err, tc.failure)
				require.Zero(t, n)
			}
		})
	}
	var total, retries int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*),count(fallback_reason) FROM model_attempts WHERE bot_id=$1`, bot).Scan(&total, &retries))
	require.Equal(t, 11, total)
	require.Equal(t, 3, retries)
}
