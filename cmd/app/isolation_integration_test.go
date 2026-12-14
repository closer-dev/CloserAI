package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"closerai/internal/auth/infra/security"
	"closerai/internal/kernel"
	"closerai/internal/platform/config"
	"closerai/internal/platform/db"
	"closerai/internal/platform/jobs"
	"closerai/internal/platform/llm"
)

// Exercise the assembled HTTP router, real auth state, PostgreSQL, River and
// retrieval. Every corpus has the same vector: access filters must do the work.
func TestTenantIsolationAPI(t *testing.T) {
	database := os.Getenv("TEST_DATABASE_URL")
	if database == "" {
		t.Skip("TEST_DATABASE_URL is required")
	}
	u, err := url.Parse(database)
	require.NoError(t, err)
	require.Contains(t, strings.ToLower(u.Path), "test", "use a dedicated test database")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	pool, err := db.Connect(ctx, database)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.NoError(t, db.Migrate(ctx, pool))
	require.NoError(t, jobs.Migrate(ctx, pool))
	type sentMessage struct {
		ChatID int64  `json:"chat_id"`
		Text   string `json:"text"`
	}
	sent := make(chan sentMessage, 64)
	inline := make(chan string, 8)
	telegram := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			token := strings.Split(strings.TrimPrefix(r.URL.Path, "/bot"), "/")[0]
			id, _ := strconv.ParseInt(strings.Split(token, ":")[0], 10, 64)
			fmt.Fprintf(w, `{"ok":true,"result":{"id":%d,"username":"isolation_%d_bot","is_bot":true}}`, id, id)
		case strings.HasSuffix(r.URL.Path, "/getFile"):
			fmt.Fprint(w, `{"ok":true,"result":{"file_path":"private.txt","file_size":40}}`)
		case strings.Contains(r.URL.Path, "/file/bot"):
			fmt.Fprint(w, "Личный документ PRIVATE_CANARY. Доставка семь дней.")
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			var m sentMessage
			if json.NewDecoder(r.Body).Decode(&m) != nil {
				w.WriteHeader(400)
				return
			}
			sent <- m
			fmt.Fprint(w, `{"ok":true,"result":{"message_id":100}}`)
		case strings.HasSuffix(r.URL.Path, "/answerInlineQuery"):
			b, _ := io.ReadAll(r.Body)
			inline <- string(b)
			fmt.Fprint(w, `{"ok":true,"result":true}`)
		default:
			fmt.Fprint(w, `{"ok":true,"result":true}`)
		}
	}))
	t.Cleanup(telegram.Close)
	cfg := config.Config{Env: "test", DatabaseURL: database, JWTSecret: "isolation-test-signing-secret", EncryptionKey: "ZGV2LWVuY3J5cHRpb24ta2V5LTMyLWJ5dGVzLWxvbmc=", TelegramMode: "polling", TelegramAPIURL: telegram.URL, OllamaURL: telegram.URL, LLMEmbedModel: "isolation-fake", LLMChatModel: "isolation-fake", RAGContextTokens: 8192, RAGChunkRunes: 1500, RAGChunkOverlapRunes: 150, JobsMaxWorkers: 1, GenerationDailyBudget: 1000000, GenerationGlobalConcurrent: 4, GenerationTenantConcurrent: 2}
	p, err := newPlatform(ctx, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), pool)
	require.NoError(t, err)
	var mu sync.Mutex
	var prompts []string
	p.LLM = llm.Fake{
		EmbedFunc: func(_ context.Context, texts []string) ([][]float32, error) {
			vectors := make([][]float32, len(texts))
			for i := range vectors {
				vectors[i] = make([]float32, 1024)
				vectors[i][0] = 1
			}
			return vectors, nil
		},
		ChatFunc: func(_ context.Context, input []llm.Message, _ llm.ChatOptions) (string, error) {
			var b strings.Builder
			for _, m := range input {
				b.WriteString(m.Content)
			}
			mu.Lock()
			prompts = append(prompts, b.String())
			mu.Unlock()
			return "Доставка по указанным условиям. [1]", nil
		},
	}
	router, _, err := newRouter(cfg, p)
	require.NoError(t, err)
	owners := [2]kernel.Identity{createWorkflowActor(t, pool, uuid.Nil, kernel.RoleOwner), createWorkflowActor(t, pool, uuid.Nil, kernel.RoleOwner)}
	operators := [2]kernel.Identity{createWorkflowActor(t, pool, owners[0].TenantID, kernel.RoleOperator), createWorkflowActor(t, pool, owners[1].TenantID, kernel.RoleOperator)}
	// The queue is stopped before fixtures are deleted. Only this test's jobs are removed.
	t.Cleanup(func() {
		stop, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		require.NoError(t, p.Jobs.Stop(stop))
		for _, o := range owners {
			_, e := pool.Exec(context.Background(), `DELETE FROM river_job WHERE COALESCE(args->>'tenant_id',args->>'TenantID')=$1`, o.TenantID.String())
			require.NoError(t, e)
		}
		cancel()
	})
	require.NoError(t, p.Jobs.Start(ctx))
	request := func(actor kernel.Identity, method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		token, e := security.NewJWT(cfg.JWTSecret).Issue(actor)
		require.NoError(t, e)
		r.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, r)
		return rec
	}
	check := func(actor kernel.Identity, method, path, body string, code int) *httptest.ResponseRecorder {
		t.Helper()
		r := request(actor, method, path, body)
		require.Equal(t, code, r.Code, "%s %s: %s", method, path, r.Body.String())
		return r
	}
	upload := func(actor kernel.Identity, title string) uuid.UUID {
		var b bytes.Buffer
		form := multipart.NewWriter(&b)
		f, e := form.CreateFormFile("file", title+".txt")
		require.NoError(t, e)
		_, e = io.WriteString(f, "Доставка "+title+" занимает семь дней.")
		require.NoError(t, e)
		require.NoError(t, form.Close())
		r := httptest.NewRequest("POST", "/api/documents", &b)
		r.Header.Set("Content-Type", form.FormDataContentType())
		token, e := security.NewJWT(cfg.JWTSecret).Issue(actor)
		require.NoError(t, e)
		r.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, r)
		require.Equal(t, 202, rec.Code, rec.Body.String())
		var d struct{ ID uuid.UUID }
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &d))
		require.NotEqual(t, uuid.Nil, d.ID)
		return d.ID
	}
	type testBot struct {
		ID     uuid.UUID
		Secret string
		TG     int64
	}
	connect := func(actor kernel.Identity, id int64) testBot {
		body := fmt.Sprintf(`{"token":"%d:abcdefghijklmnopqrstuvwxyz_123456789","system_prompt":"PROMPT_%s"}`, id, actor.TenantID)
		rec := check(actor, "POST", "/api/bots", body, 201)
		var b testBot
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &b))
		b.TG = id
		require.NoError(t, pool.QueryRow(ctx, "SELECT webhook_secret FROM bots WHERE id=$1", b.ID).Scan(&b.Secret))
		require.NotContains(t, rec.Body.String(), b.Secret)
		require.NotContains(t, rec.Body.String(), "abcdefghijklmnopqrstuvwxyz")
		return b
	}
	base := time.Now().UnixNano() / 1000
	bots := [2]testBot{connect(owners[0], base), connect(owners[1], base+1)}
	extraBot := connect(owners[0], base+2)
	docs := [2]uuid.UUID{upload(owners[0], "TENANT_A_CANARY"), upload(owners[1], "TENANT_B_CANARY")}
	unpublished := upload(owners[0], "UNPUBLISHED_CANARY")
	for _, id := range append(docs[:], unpublished) {
		require.Eventually(t, func() bool {
			var state string
			return pool.QueryRow(ctx, "SELECT status FROM documents WHERE id=$1", id).Scan(&state) == nil && state == "ready"
		}, 15*time.Second, 30*time.Millisecond)
	}
	for i := range owners {
		check(owners[i], "PATCH", "/api/documents/"+docs[i].String()+"/publication", `{"published":true}`, 204)
	}
	var update int64 = 100
	webhook := func(bot testBot, secret, body string) int {
		r := httptest.NewRequest("POST", "/tg/webhook/"+bot.ID.String(), strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Telegram-Bot-Api-Secret-Token", secret)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, r)
		return rec.Code
	}
	message := func(bot testBot, user, chat int64, text string, document bool) {
		update++
		kind := "private"
		if chat < 0 {
			kind = "supergroup"
		}
		m := map[string]any{"message_id": update, "date": time.Now().Unix(), "from": map[string]any{"id": user, "first_name": "Isolation"}, "chat": map[string]any{"id": chat, "type": kind}, "text": text}
		if document {
			delete(m, "text")
			m["document"] = map[string]any{"file_id": "private", "file_name": "PRIVATE_CANARY.txt", "file_size": 60}
		}
		b, e := json.Marshal(map[string]any{"update_id": update, "message": m})
		require.NoError(t, e)
		require.Equal(t, 200, webhook(bot, bot.Secret, string(b)))
	}
	receive := func(chat int64) string {
		t.Helper()
		m := nextTelegramEvent(t, sent)
		require.Equal(t, chat, m.ChatID)
		return m.Text
	}

	t.Run("known_foreign_UUIDs_and_roles", func(t *testing.T) {
		for i, owner := range owners {
			other := owners[1-i]
			operator := operators[i]
			foreignBot := bots[1-i].ID.String()
			foreignDoc := docs[1-i].String()
			for _, actor := range []kernel.Identity{owner, operator} {
				for path, ownID := range map[string]string{"/api/bots": bots[i].ID.String(), "/api/documents": docs[i].String(), "/api/users": operator.UserID.String(), "/api/tenant": owner.TenantID.String()} {
					body := check(actor, "GET", path+"?tenant_id="+other.TenantID.String(), "", 200).Body.String()
					require.Contains(t, body, ownID)
					require.NotContains(t, body, other.TenantID.String())
					require.NotContains(t, body, foreignDoc)
					require.NotContains(t, body, foreignBot)
					require.NotContains(t, body, operators[1-i].UserID.String())
				}
				check(actor, "GET", "/api/bots/"+foreignBot, "", 404)
			}
			check(owner, "PATCH", "/api/bots/"+foreignBot, `{"greeting":"intrusion","is_active":false}`, 404)
			check(owner, "DELETE", "/api/bots/"+foreignBot, "", 404)
			check(owner, "DELETE", "/api/documents/"+foreignDoc, "", 404)
			check(owner, "PATCH", "/api/documents/"+foreignDoc+"/publication", `{"published":false}`, 404)
			// Retry intentionally uses the same conflict response for unknown and ineligible files.
			// A failed indexing attempt has no committed chunks. Use a separate
			// retryable fixture rather than corrupting an already indexed file.
			var retryID uuid.UUID
			require.NoError(t, pool.QueryRow(ctx, `INSERT INTO documents
                (tenant_id,title,source_type,filename,original,embed_model,status,index_retryable)
                VALUES ($1,'Retry fixture','file','retry.txt',$2,$3,'failed',true) RETURNING id`,
				other.TenantID, []byte("Повтор индексации."), cfg.LLMEmbedModel).Scan(&retryID))
			foreignDoc = retryID.String()
			var before int
			require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM river_job WHERE args->>'document_id'=$1", foreignDoc).Scan(&before))
			check(owner, "POST", "/api/documents/"+foreignDoc+"/retry", "", 409)
			var state string
			require.NoError(t, pool.QueryRow(ctx, "SELECT status FROM documents WHERE id=$1", retryID).Scan(&state))
			require.Equal(t, "failed", state)
			var after int
			require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM river_job WHERE args->>'document_id'=$1", foreignDoc).Scan(&after))
			require.Equal(t, before, after)
			check(other, "POST", "/api/documents/"+foreignDoc+"/retry", "", 204)
			require.Eventually(t, func() bool {
				return pool.QueryRow(ctx, "SELECT status FROM documents WHERE id=$1", retryID).Scan(&state) == nil && state == "ready"
			}, 15*time.Second, 30*time.Millisecond)
			check(owner, "PATCH", "/api/users/"+operators[1-i].UserID.String(), `{"role":"owner","is_active":false}`, 404)
			for _, target := range []uuid.UUID{operator.UserID, owner.UserID, operators[1-i].UserID} {
				check(operator, "PATCH", "/api/users/"+target.String(), `{"role":"owner"}`, 403)
			}
			check(operator, "POST", "/api/users", `{"name":"bad","email":"bad@isolation.invalid","password":"password123","role":"owner"}`, 403)
			for _, id := range []uuid.UUID{docs[i], docs[1-i]} {
				path := "/api/documents/" + id.String()
				check(operator, "DELETE", path, "", 403)
				check(operator, "POST", path+"/retry", "", 403)
				check(operator, "PATCH", path+"/publication", `{"published":true}`, 403)
			}
			check(operator, "POST", "/api/documents", "", 403)
			check(operator, "POST", "/api/bots", `{"token":"invalid"}`, 403)
			check(operator, "PATCH", "/api/bots/"+bots[i].ID.String(), `{"greeting":"bad"}`, 403)
			check(operator, "DELETE", "/api/bots/"+bots[i].ID.String(), "", 403)
			check(operator, "POST", "/api/rag/test", `{"question":"Доставка"}`, 403)
			check(owner, "POST", "/api/rag/test", fmt.Sprintf(`{"question":"Доставка","bot_id":%q}`, foreignBot), 404)
			check(owner, "PATCH", "/api/bots/"+bots[i].ID.String(), `{"greeting":"own greeting"}`, 200)
			body := check(other, "GET", "/api/bots/"+foreignBot, "", 200).Body.String()
			require.NotContains(t, body, "intrusion")
			require.Contains(t, body, `"is_active":true`)
			body = check(other, "GET", "/api/users", "", 200).Body.String()
			require.Contains(t, body, `"role":"operator"`)
			require.Contains(t, body, `"is_active":true`)
		}
	})
	t.Run("rag_context_and_sources", func(t *testing.T) {
		for i, owner := range owners {
			mu.Lock()
			prompts = nil
			mu.Unlock()
			body := check(owner, "POST", "/api/rag/test", fmt.Sprintf(`{"question":"Доставка","bot_id":%q,"tenant_id":%q}`, bots[i].ID, owners[1-i].TenantID), 200).Body.String()
			var answer struct{ Sources []kernel.Source }
			require.NoError(t, json.Unmarshal([]byte(body), &answer))
			require.NotEmpty(t, answer.Sources)
			for _, s := range answer.Sources {
				require.NotEqual(t, docs[1-i], s.DocumentID)
			}
			require.Contains(t, body, docs[i].String())
			require.NotContains(t, body, docs[1-i].String())
			mu.Lock()
			snapshot := append([]string(nil), prompts...)
			mu.Unlock()
			require.Len(t, snapshot, 1)
			require.Contains(t, snapshot[0], []string{"TENANT_A_CANARY", "TENANT_B_CANARY"}[i])
			require.NotContains(t, snapshot[0], []string{"TENANT_A_CANARY", "TENANT_B_CANARY"}[1-i])
			require.Contains(t, snapshot[0], "PROMPT_"+owner.TenantID.String())
			require.NotContains(t, snapshot[0], "PROMPT_"+owners[1-i].TenantID.String())
		}
	})
	t.Run("conversation_history_and_actions", func(t *testing.T) {
		for i, bot := range bots {
			message(bot, 81001, 81001, "/operator", false)
			receive(81001)
			var id uuid.UUID
			require.Eventually(t, func() bool {
				return pool.QueryRow(ctx, "SELECT id FROM conversations WHERE bot_id=$1 AND status='waiting_operator'", bot.ID).Scan(&id) == nil
			}, 10*time.Second, 30*time.Millisecond)
			path := "/api/conversations/" + id.String()
			for _, foreign := range []kernel.Identity{owners[1-i], operators[1-i]} {
				check(foreign, "GET", path, "", 404)
				check(foreign, "GET", path+"?before=999999", "", 404)
				for _, action := range []string{"take", "release", "close"} {
					check(foreign, "POST", path+"/"+action, "", 404)
				}
				check(foreign, "POST", path+"/messages", `{"text":"foreign message"}`, 404)
				require.NotContains(t, check(foreign, "GET", "/api/conversations?bot_id="+bot.ID.String(), "", 200).Body.String(), id.String())
				require.JSONEq(t, `{}`, check(foreign, "GET", "/api/conversations/summary?bot_id="+bot.ID.String(), "", 200).Body.String())
			}
			body := check(operators[i], "GET", path, "", 200).Body.String()
			require.Contains(t, body, "/operator")
			require.NotContains(t, body, "foreign message")
			check(operators[i], "POST", path+"/take", "", 204)
			check(operators[i], "POST", path+"/messages", `{"text":"own reply"}`, 201)
			require.Contains(t, receive(81001), "own reply")
			check(operators[i], "POST", path+"/release", "", 204)
			check(owners[i], "POST", path+"/close", "", 204)
		}
	})
	t.Run("personal_sender_bot_and_group_boundaries", func(t *testing.T) {
		message(bots[0], 81001, 81001, "", true)
		require.Contains(t, receive(81001), "Файл принят")
		var privateID uuid.UUID
		require.Eventually(t, func() bool {
			return pool.QueryRow(ctx, "SELECT id FROM documents WHERE telegram_bot_id=$1 AND telegram_user_id=81001 AND status='ready'", bots[0].ID).Scan(&privateID) == nil
		}, 15*time.Second, 30*time.Millisecond)
		for _, actor := range owners {
			require.NotContains(t, check(actor, "GET", "/api/documents", "", 200).Body.String(), privateID.String())
			check(actor, "DELETE", "/api/documents/"+privateID.String(), "", 404)
			check(actor, "PATCH", "/api/documents/"+privateID.String()+"/publication", `{"published":true}`, 404)
			check(actor, "POST", "/api/documents/"+privateID.String()+"/retry", "", 409)
			require.NotContains(t, check(actor, "POST", "/api/rag/test", `{"question":"Доставка"}`, 200).Body.String(), "PRIVATE_CANARY")
		}
		mu.Lock()
		prompts = nil
		mu.Unlock()
		message(bots[0], 81001, 81001, "/doc Доставка", false)
		receive(81001)
		mu.Lock()
		snapshot := append([]string(nil), prompts...)
		mu.Unlock()
		require.Len(t, snapshot, 1)
		require.Contains(t, snapshot[0], "PRIVATE_CANARY")
		require.NotContains(t, snapshot[0], "TENANT_A_CANARY")
		for _, c := range []struct {
			bot  testBot
			user int64
		}{{bots[0], 81002}, {bots[1], 81001}, {extraBot, 81001}} {
			mu.Lock()
			prompts = nil
			mu.Unlock()
			message(c.bot, c.user, c.user, "/files", false)
			require.NotContains(t, receive(c.user), "PRIVATE_CANARY")
			message(c.bot, c.user, c.user, "/doc Доставка", false)
			receive(c.user)
			mu.Lock()
			snapshot = append([]string(nil), prompts...)
			mu.Unlock()
			require.Empty(t, snapshot)
			message(c.bot, c.user, c.user, "/forget "+privateID.String(), false)
			receive(c.user)
			var remaining int
			require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM documents WHERE id=$1", privateID).Scan(&remaining))
			require.Equal(t, 1, remaining)
		}
		for i, bot := range bots {
			mu.Lock()
			prompts = nil
			mu.Unlock()
			message(bot, 81001, -81001, "/ask Доставка", false)
			receive(-81001)
			mu.Lock()
			snapshot = append([]string(nil), prompts...)
			mu.Unlock()
			require.Len(t, snapshot, 1)
			require.Contains(t, snapshot[0], []string{"TENANT_A_CANARY", "TENANT_B_CANARY"}[i])
			for _, forbidden := range []string{"PRIVATE_CANARY", "UNPUBLISHED_CANARY", []string{"TENANT_A_CANARY", "TENANT_B_CANARY"}[1-i]} {
				require.NotContains(t, snapshot[0], forbidden)
			}
			update++
			payload := fmt.Sprintf(`{"update_id":%d,"inline_query":{"id":"inline-%d","from":{"id":81001},"query":"Доставка","offset":""}}`, update, update)
			require.Equal(t, 200, webhook(bot, bot.Secret, payload))
			result := nextTelegramEvent(t, inline)
			require.Contains(t, result, []string{"TENANT_A_CANARY", "TENANT_B_CANARY"}[i])
			require.NotContains(t, result, "PRIVATE_CANARY")
			require.NotContains(t, result, "UNPUBLISHED_CANARY")
			require.NotContains(t, result, []string{"TENANT_A_CANARY", "TENANT_B_CANARY"}[1-i])
		}
		// One company's secret cannot authenticate an update to another bot.
		require.Equal(t, 401, webhook(bots[1], bots[0].Secret, `{"update_id":999999}`))
		message(bots[0], 81001, 81001, "/forget "+privateID.String(), false)
		require.Contains(t, receive(81001), "Файл удалён")
	})
}
