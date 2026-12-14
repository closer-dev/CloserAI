package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"closerai/internal/auth/infra/security"
	"closerai/internal/kernel"
	"closerai/internal/platform/config"
	"closerai/internal/platform/db"
	"closerai/internal/platform/jobs"
	"closerai/internal/platform/limits"
	"closerai/internal/platform/llm"
	"closerai/internal/verdict"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestVerdictClosureAPI(t *testing.T) {
	database := os.Getenv("TEST_DATABASE_URL")
	if database == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	require.Contains(t, database, "test")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	pool, err := db.Connect(ctx, database)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.NoError(t, db.Migrate(ctx, pool))
	require.NoError(t, jobs.Migrate(ctx, pool))
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"models":[]}`) }))
	t.Cleanup(stub.Close)
	cfg := config.Config{Env: "test", JWTSecret: "verdict-test-secret", EncryptionKey: "ZGV2LWVuY3J5cHRpb24ta2V5LTMyLWJ5dGVzLWxvbmc=", TelegramMode: "polling", TelegramAPIURL: stub.URL, OllamaURL: stub.URL, LLMChatModel: "fake", LLMEmbedModel: "fake", JobsMaxWorkers: 4, GenerationDailyBudget: 1000000, GenerationGlobalConcurrent: 4, GenerationTenantConcurrent: 2}
	p, err := newPlatform(ctx, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), pool)
	require.NoError(t, err)
	var mu sync.Mutex
	var inputs []string
	p.LLM = limits.Provider{Store: p.Limits, Provider: llm.Fake{ChatFunc: func(_ context.Context, msgs []llm.Message, opts llm.ChatOptions) (string, error) {
		mu.Lock()
		inputs = append(inputs, msgs[1].Content)
		mu.Unlock()
		if opts.OnUsage != nil {
			opts.OnUsage(kernel.TokenUsage{Prompt: 100, Completion: 50, Total: 150})
		}
		return `{"resolved":true,"category":"доставка","sentiment":"neutral","summary":"Клиент получил ответ","needs_followup":false}`, nil
	}}}
	router, mods, err := newRouter(cfg, p)
	require.NoError(t, err)
	owner := createWorkflowActor(t, pool, uuid.Nil, kernel.RoleOwner)
	foreign := createWorkflowActor(t, pool, uuid.Nil, kernel.RoleOwner)
	t.Cleanup(func() {
		stop, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		require.NoError(t, p.Jobs.Stop(stop))
		_, err := pool.Exec(context.Background(), `DELETE FROM river_job WHERE args->>'tenant_id'=$1`, owner.TenantID.String())
		require.NoError(t, err)
	})
	var bot, cust uuid.UUID
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO bots(tenant_id,tg_bot_id,username,token_enc,webhook_secret) VALUES($1,$2,'verdict_bot','\x00','secret') RETURNING id`, owner.TenantID, int64(uuid.New().ID())).Scan(&bot))
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO customers(tenant_id,tg_user_id) VALUES($1,123) RETURNING id`, owner.TenantID).Scan(&cust))
	request := func(actor kernel.Identity, method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		if actor.UserID != uuid.Nil {
			token, e := security.NewJWT(cfg.JWTSecret).Issue(actor)
			require.NoError(t, e)
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	var manual uuid.UUID
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO conversations(tenant_id,bot_id,customer_id) VALUES($1,$2,$3) RETURNING id`, owner.TenantID, bot, cust).Scan(&manual))
	for i := 0; i < 105; i++ {
		_, err := pool.Exec(ctx, `INSERT INTO messages(conversation_id,sender,text) VALUES($1,'customer',$2)`, manual, fmt.Sprintf("message-%03d", i))
		require.NoError(t, err)
	}
	require.Equal(t, 200, request(owner, "GET", "/api/conversations/"+manual.String()+"/verdict").Code)
	require.NoError(t, p.Jobs.Start(ctx))
	require.Equal(t, 204, request(owner, "POST", "/api/conversations/"+manual.String()+"/close").Code)
	wait := func(id uuid.UUID) {
		t.Helper()
		require.Eventually(t, func() bool {
			var n int
			err := pool.QueryRow(ctx, `SELECT count(*) FROM verdicts WHERE conversation_id=$1`, id).Scan(&n)
			return err == nil && n == 1
		}, 15*time.Second, 30*time.Millisecond)
	}
	wait(manual)
	var auto uuid.UUID
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO conversations(tenant_id,bot_id,customer_id,last_message_at) VALUES($1,$2,$3,now()-interval '2 days') RETURNING id`, owner.TenantID, bot, cust).Scan(&auto))
	_, err = pool.Exec(ctx, `INSERT INTO messages(conversation_id,sender,text,created_at) VALUES($1,'customer','auto-close-question',now()-interval '2 days')`, auto)
	require.NoError(t, err)
	require.NoError(t, mods.Conversation.Service.CloseInactive(ctx, 24*time.Hour))
	wait(auto)
	var billed int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM model_attempts WHERE tenant_id=$1 AND bot_id=$2 AND purpose='verdict' AND state='ok'", owner.TenantID, bot).Scan(&billed))
	require.Equal(t, 2, billed)
	for _, id := range []uuid.UUID{manual, auto} {
		path := "/api/conversations/" + id.String() + "/verdict"
		rec := request(owner, "GET", path)
		require.Equal(t, 200, rec.Code)
		require.Contains(t, rec.Body.String(), `"status":"succeeded"`)
		require.Contains(t, rec.Body.String(), `"resolved":true`)
		require.Equal(t, 404, request(foreign, "GET", path).Code)
		require.Equal(t, 401, request(kernel.Identity{}, "GET", path).Code)
	}
	mu.Lock()
	snapshot := append([]string(nil), inputs...)
	mu.Unlock()
	var transcript string
	for _, text := range snapshot {
		if strings.Contains(text, "message-000") {
			transcript = text
		}
	}
	require.NotEmpty(t, transcript)
	require.Less(t, strings.Index(transcript, "message-000"), strings.Index(transcript, "message-104"))
	require.Contains(t, transcript, "message-104")
	recovery := &verdict.Service{Pool: pool, History: mods.Conversation.Service, Model: p.LLM}
	require.NoError(t, recovery.Process(ctx, verdict.Task{TenantID: owner.TenantID, ConversationID: manual}))
	mu.Lock()
	require.Len(t, inputs, len(snapshot))
	mu.Unlock()
	var spent int
	require.NoError(t, pool.QueryRow(ctx, `SELECT spent FROM generation_budgets WHERE tenant_id=$1`, owner.TenantID).Scan(&spent))
	require.Equal(t, 300, spent)
	// An oversized complete history fails visibly without calling the model.
	var large uuid.UUID
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO conversations(tenant_id,bot_id,customer_id,status,closed_at) VALUES($1,$2,$3,'closed',now()) RETURNING id`, owner.TenantID, bot, cust).Scan(&large))
	_, err = pool.Exec(ctx, `INSERT INTO messages(conversation_id,sender,text) VALUES($1,'customer',$2)`, large, strings.Repeat("a", 97000))
	require.NoError(t, err)
	require.NoError(t, recovery.Process(ctx, verdict.Task{TenantID: owner.TenantID, ConversationID: large}))
	state, err := recovery.Get(ctx, owner.TenantID, large)
	require.NoError(t, err)
	require.Equal(t, "failed", state.Status)
	require.Equal(t, "history_too_large", state.ErrorCode)
}
