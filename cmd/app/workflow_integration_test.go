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
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"closerai/internal/auth/infra/security"
	botapp "closerai/internal/bot/app"
	"closerai/internal/kernel"
	"closerai/internal/platform/config"
	"closerai/internal/platform/db"
	"closerai/internal/platform/jobs"
	"closerai/internal/platform/llm"
)

func TestTelegramKnowledgeWorkflow(t *testing.T) {
	database := os.Getenv("TEST_DATABASE_URL")
	if database == "" {
		t.Skip("TEST_DATABASE_URL is required")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, database)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.NoError(t, db.Migrate(ctx, pool))
	require.NoError(t, jobs.Migrate(ctx, pool))

	var speechCalls atomic.Int64
	var spoken atomic.Value
	spoken.Store("Сколько дней занимает доставка?")
	var sendCalls atomic.Int64
	var messageID atomic.Int64

	replies := make(chan telegramReply, 20)
	queries := make(chan string, 12)
	type album struct {
		ChatID   string
		Caption  string
		Contents map[string]string
	}
	albums := make(chan album, 2)
	telegram := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/getMe"):
			fmt.Fprint(w, `{"ok":true,"result":{"id":5432198,"username":"closer_test_bot","is_bot":true}}`)
		case r.URL.Path == "/speech":
			speechCalls.Add(1)
			if r.Header.Get("Authorization") != "Bearer test-speech" || r.ParseMultipartForm(1<<20) != nil || r.FormValue("model") != "local-test" {
				w.WriteHeader(400)
				return
			}
			file, _, err := r.FormFile("file")
			if err != nil {
				w.WriteHeader(400)
				return
			}
			defer file.Close()
			b, _ := io.ReadAll(file)
			if string(b) != "OggS-fixture" {
				w.WriteHeader(422)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"text": spoken.Load()})
		case strings.Contains(r.URL.Path, "/file/bot") && strings.HasSuffix(r.URL.Path, "/voice/test.oga"):
			fmt.Fprint(w, "OggS-fixture")
		case strings.HasSuffix(r.URL.Path, "/getFile"):
			var fv struct {
				ID string `json:"file_id"`
			}
			_ = json.NewDecoder(r.Body).Decode(&fv)
			if fv.ID == "voice-test" {
				fmt.Fprint(w, `{"ok":true,"result":{"file_path":"voice/test.oga","file_size":12}}`)
				return
			}
			fmt.Fprint(w, `{"ok":true,"result":{"file_path":"documents/private.txt","file_size":74}}`)
		case strings.Contains(r.URL.Path, "/file/bot") && strings.HasSuffix(r.URL.Path, "/documents/private.txt"):
			fmt.Fprint(w, "Личный проект Фиалка. Код для демонстрации — 91827.")
		case strings.HasSuffix(r.URL.Path, "/answerInlineQuery") || strings.HasSuffix(r.URL.Path, "/answerGuestQuery"):
			payload, _ := io.ReadAll(r.Body)
			queries <- string(payload)
			fmt.Fprint(w, `{"ok":true,"result":true}`)
		case strings.HasSuffix(r.URL.Path, "/sendMediaGroup"):
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			defer r.MultipartForm.RemoveAll()
			var media []struct {
				Type      string `json:"type"`
				Media     string `json:"media"`
				Caption   string `json:"caption"`
				ParseMode string `json:"parse_mode"`
			}
			if err := json.Unmarshal([]byte(r.FormValue("media")), &media); err != nil || len(media) != 3 || media[0].ParseMode != "HTML" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			sent := album{ChatID: r.FormValue("chat_id"), Caption: media[0].Caption, Contents: make(map[string]string)}
			for _, item := range media {
				if item.Type != "document" || !strings.HasPrefix(item.Media, "attach://") {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				file, header, err := r.FormFile(strings.TrimPrefix(item.Media, "attach://"))
				if err != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				content, err := io.ReadAll(file)
				file.Close()
				if err != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				sent.Contents[header.Filename] = string(content)
			}
			albums <- sent
			fmt.Fprint(w, `{"ok":true,"result":[]}`)
		case strings.HasSuffix(r.URL.Path, "/sendPhoto"):
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				http.Error(w, "invalid form", 400)
				return
			}
			defer r.MultipartForm.RemoveAll()
			photo, _, err := r.FormFile("photo")
			if err != nil {
				http.Error(w, "missing photo", 400)
				return
			}
			photo.Close()
			if r.FormValue("caption") == "" || r.FormValue("reply_markup") == "" || r.FormValue("reply_parameters") == "" {
				http.Error(w, "missing caption, menu or reply", 400)
				return
			}
			sendCalls.Add(1)
			if r.FormValue("chat_id") == "43" {
				fmt.Fprint(w, `{"ok":false,"error_code":403,"description":"bot was blocked"}`)
				return
			}
			fmt.Fprintf(w, `{"ok":true,"result":{"message_id":%d}}`, 1000+messageID.Add(1))
		case strings.HasSuffix(r.URL.Path, "/sendMessage"):
			var message telegramReply
			if err := json.NewDecoder(r.Body).Decode(&message); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			sendCalls.Add(1)
			if message.ChatID < 0 || message.ChatID >= 44 {
				replies <- message
			}
			if message.ChatID == 43 {
				w.WriteHeader(http.StatusForbidden)
				fmt.Fprint(w, `{"ok":false,"error_code":403,"description":"bot was blocked"}`)
				return
			}
			fmt.Fprintf(w, `{"ok":true,"result":{"message_id":%d}}`, 1000+messageID.Add(1))
		default:
			fmt.Fprint(w, `{"ok":true,"result":true}`)
		}
	}))
	t.Cleanup(telegram.Close)

	t.Setenv("DATABASE_URL", database)
	t.Setenv("JWT_SECRET", "integration-secret-for-token-signing")
	t.Setenv("ENCRYPTION_KEY", "ZGV2LWVuY3J5cHRpb24ta2V5LTMyLWJ5dGVzLWxvbmc=")
	t.Setenv("SPEECH_API_URL", telegram.URL+"/speech")
	t.Setenv("SPEECH_API_KEY", "test-speech")
	t.Setenv("SPEECH_MODEL", "local-test")
	t.Setenv("LLM_CHAT_API_URL", "")
	t.Setenv("LLM_CHAT_API_KEY", "")
	t.Setenv("OLLAMA_URL", telegram.URL)
	t.Setenv("JOBS_MAX_WORKERS", "1")
	t.Setenv("TG_MODE", "polling")
	t.Setenv("TG_BOT_TOKEN", "")
	t.Setenv("TG_API_URL", telegram.URL)
	cfg, err := config.Load()
	require.NoError(t, err)
	platform, err := newPlatform(ctx, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), pool)
	require.NoError(t, err)
	started := make(chan struct{}, 1)
	interrupted := make(chan struct{}, 1)
	platform.LLM = llm.Fake{
		EmbedFunc: func(_ context.Context, texts []string) ([][]float32, error) {
			vectors := make([][]float32, len(texts))
			for i := range vectors {
				vectors[i] = make([]float32, 1024)
				vectors[i][0] = 1
			}
			return vectors, nil
		},
		ChatFunc: func(generation context.Context, input []llm.Message, opts llm.ChatOptions) (string, error) {
			if opts.OnUsage != nil {
				opts.OnUsage(kernel.TokenUsage{Prompt: 1000, Completion: 200, Total: 1200})
			}
			if text, ok := demoCost(input[1].Content); ok {
				return text, nil
			}
			if len(input) == 2 && strings.HasPrefix(input[0].Content, "Translate only") {
				var p struct{ Target, Text string }
				_ = json.Unmarshal([]byte(input[1].Content), &p)
				if strings.Contains(p.Text, "сломанный тест") {
					return "lost identifiers", nil
				}
				if p.Target == "русский" {
					return "Где заказ ⟦0⟧?", nil
				}
				return "Ձեր պատվերը ⟦0⟧ արժե ⟦1⟧", nil
			}
			if opts.JSONSchema != nil {
				return `{"replies":[{"messages":[1,2],"text":"С учётом уточнения — два дня.","sources":[1]}]}`, nil
			}
			if strings.Contains(input[1].Content, "Проверка прерывания") {
				started <- struct{}{}
				<-generation.Done()
				interrupted <- struct{}{}
				return "", generation.Err()
			}
			for _, item := range input {
				var excerpts struct{ Sources []struct{ Text string } }
				_ = json.Unmarshal([]byte(item.Content), &excerpts)
				for i, src := range excerpts.Sources {
					if strings.Contains(src.Text, "доставки три дня") {
						return fmt.Sprintf("Доставка занимает три дня. [%d]", i+1), nil
					}
				}
				var query struct{ Question string }
				_ = json.Unmarshal([]byte(item.Content), &query)
				if strings.Contains(query.Question, "продлить хранение") {
					if strings.Contains(item.Content, "согласуется с пунктом") {
						return "Продление согласуется с пунктом выдачи. [1]", nil
					}
					return "NEED_OPERATOR", nil
				}
				if strings.Contains(item.Content, "Личный проект Фиалка") {
					return "В личном документе указан код 91827. [1]", nil
				}
			}
			return "Доставка занимает два дня. [1]", nil
		},
	}
	router, modules, err := newRouter(cfg, platform)
	require.NoError(t, err)
	owner := createWorkflowActor(t, pool, uuid.Nil, kernel.RoleOwner)
	operator := createWorkflowActor(t, pool, owner.TenantID, kernel.RoleOperator)
	other := createWorkflowActor(t, pool, uuid.Nil, kernel.RoleOwner)
	require.NoError(t, platform.Jobs.Start(ctx))
	t.Cleanup(func() {
		cancelCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, platform.Jobs.Stop(cancelCtx))
	})
	bot, err := modules.Bot.Service.Connect(ctx, owner.TenantID, botapp.ConnectInput{Token: "5432198:integration_token_abcdefghijklmnopqrstuvwxyz"})
	require.NoError(t, err)
	require.NotEmpty(t, bot.WebhookSecret)

	request := func(method, path string, body io.Reader, contentType, secret string, actor *kernel.Identity) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, body)
		r.Header.Set("Content-Type", contentType)
		r.Header.Set("X-Telegram-Bot-Api-Secret-Token", secret)
		if actor != nil {
			token, err := security.NewJWT(cfg.JWTSecret).Issue(*actor)
			if err != nil {
				panic(err)
			}
			r.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, r)
		return rec
	}
	// Each read is checked with a positive control on a real, tenant-scoped bot.
	for _, resource := range []string{"tools", "scope", "report", "drafts", "reviews", "controls", "calendars"} {
		t.Run("access/"+resource, func(t *testing.T) {
			path := "/api/support/" + bot.ID.String() + "/" + resource
			operatorStatus := http.StatusForbidden
			if resource == "calendars" {
				operatorStatus = http.StatusOK
			}
			for _, tc := range []struct {
				name  string
				actor *kernel.Identity
				want  int
			}{
				{"signed_out", nil, http.StatusUnauthorized},
				{"other_team", &other, http.StatusNotFound},
				{"operator", &operator, operatorStatus},
				{"owner", &owner, http.StatusOK},
			} {
				t.Run(tc.name, func(t *testing.T) {
					res := request(http.MethodGet, path, nil, "", "", tc.actor)
					require.Equal(t, tc.want, res.Code)
					if tc.want != http.StatusOK {
						require.NotContains(t, res.Body.String(), owner.TenantID.String())
						require.NotContains(t, res.Body.String(), bot.ID.String())
					}
				})
			}
		})
	}

	upload := func(filename, text string) uuid.UUID {
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		part, err := form.CreateFormFile("file", filename)
		require.NoError(t, err)
		_, err = io.WriteString(part, text)
		require.NoError(t, err)
		require.NoError(t, form.Close())
		response := request(http.MethodPost, "/api/documents", &body, form.FormDataContentType(), "", &owner)
		require.Equal(t, http.StatusAccepted, response.Code, response.Body.String())
		var doc struct{ ID uuid.UUID }
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &doc))
		return doc.ID
	}
	ready := upload("Доставка.txt", "Доставка занимает два дня. Отсчёт начинается после оплаты заказа.")
	broken := upload("broken.pdf", "this is not a PDF")
	require.Eventually(t, func() bool {
		response := request(http.MethodGet, "/api/documents", nil, "", "", &owner)
		return strings.Contains(response.Body.String(), `"status":"ready"`) && strings.Contains(response.Body.String(), `"status":"failed"`)
	}, 15*time.Second, 100*time.Millisecond)

	sandbox := func(actor *kernel.Identity) *httptest.ResponseRecorder {
		return request(http.MethodPost, "/api/rag/test", strings.NewReader(`{"question":"Сколько занимает доставка?"}`), "application/json", "", actor)
	}
	response := sandbox(&owner)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Contains(t, response.Body.String(), "Доставка занимает два дня")
	var answer struct {
		Sources []kernel.Source `json:"sources"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &answer))
	require.Len(t, answer.Sources, 1)
	require.InDelta(t, 2.0/61.0, answer.Sources[0].Score, 0.0001)
	require.Contains(t, sandbox(&other).Body.String(), "no_relevant_context")
	require.Equal(t, http.StatusNotFound, request(http.MethodDelete, "/api/documents/"+ready.String(), nil, "", "", &other).Code)
	require.Equal(t, http.StatusNoContent, request(http.MethodDelete, "/api/documents/"+broken.String(), nil, "", "", &owner).Code)

	hook := "/tg/webhook/" + bot.ID.String()
	deliver := func(secret string, update, chat int64, text string) int {
		payload := fmt.Sprintf(`{"update_id":%d,"message":{"message_id":%d,"date":%d,"from":{"id":%d,"first_name":"Telegram workflow"},"chat":{"id":%d,"type":"private"},"text":%q}}`,
			update, update, time.Now().Unix(), chat, chat, text)
		return request(http.MethodPost, hook, strings.NewReader(payload), "application/json", secret, nil).Code
	}
	require.Equal(t, http.StatusUnauthorized, deliver("wrong-secret", 1, 42, "/start"))
	require.Equal(t, http.StatusOK, deliver(bot.WebhookSecret, 1, 42, "/start"))
	require.Equal(t, http.StatusOK, deliver(bot.WebhookSecret, 1, 42, "/start"))
	require.Eventually(t, func() bool { return sendCalls.Load() == 1 }, 10*time.Second, 50*time.Millisecond)
	require.Equal(t, http.StatusOK, deliver(bot.WebhookSecret, 2, 42, "Сколько занимает доставка?"))
	require.Eventually(t, func() bool { return sendCalls.Load() == 2 }, 10*time.Second, 50*time.Millisecond)
	require.Equal(t, http.StatusOK, deliver(bot.WebhookSecret, 3, 42, "/operator"))
	var conversationID uuid.UUID
	require.Eventually(t, func() bool {
		err := pool.QueryRow(ctx, "SELECT id FROM conversations WHERE tenant_id=$1 AND status='waiting_operator'", owner.TenantID).Scan(&conversationID)
		return err == nil
	}, 10*time.Second, 50*time.Millisecond)
	path := "/api/conversations/" + conversationID.String()
	detail := request(http.MethodGet, path, nil, "", "", &owner)
	require.Equal(t, http.StatusOK, detail.Code, detail.Body.String())
	require.Contains(t, detail.Body.String(), `"sources"`)
	require.Contains(t, detail.Body.String(), "Подключаю специалиста")
	require.Equal(t, http.StatusNotFound, request(http.MethodGet, path, nil, "", "", &other).Code)
	list := request(http.MethodGet, "/api/conversations?status=waiting_operator&q=Telegram", nil, "", "", &owner)
	require.Equal(t, http.StatusOK, list.Code, list.Body.String())
	require.Contains(t, list.Body.String(), conversationID.String())
	counts := request(http.MethodGet, "/api/conversations/summary?bot_id="+bot.ID.String(), nil, "", "", &owner)
	require.Equal(t, http.StatusOK, counts.Code)
	require.JSONEq(t, `{"waiting_operator":1}`, counts.Body.String())
	require.JSONEq(t, `{}`, request(http.MethodGet, "/api/conversations/summary?bot_id="+bot.ID.String(), nil, "", "", &other).Body.String())
	require.Equal(t, http.StatusBadRequest, request(http.MethodGet, "/api/conversations/summary?bot_id=oops", nil, "", "", &owner).Code)
	require.Equal(t, http.StatusConflict, request(http.MethodPost, path+"/messages", strings.NewReader(`{"text":"Ещё не взят"}`), "application/json", "", &owner).Code)

	codes := make(chan int, 2)
	var takers sync.WaitGroup
	for _, actor := range []*kernel.Identity{&owner, &operator} {
		takers.Go(func() { codes <- request(http.MethodPost, path+"/take", nil, "", "", actor).Code })
	}
	takers.Wait()
	require.ElementsMatch(t, []int{http.StatusNoContent, http.StatusConflict}, []int{<-codes, <-codes})
	sent := request(http.MethodPost, path+"/messages", strings.NewReader(`{"text":"Здравствуйте, я помогу."}`), "application/json", "", &owner)
	require.Equal(t, http.StatusCreated, sent.Code, sent.Body.String())
	require.Contains(t, sent.Body.String(), `"sender":"operator"`)
	require.Equal(t, http.StatusNoContent, request(http.MethodPost, path+"/release", nil, "", "", &owner).Code)
	require.Equal(t, http.StatusNoContent, request(http.MethodPost, path+"/close", nil, "", "", &owner).Code)
	require.Equal(t, http.StatusOK, deliver(bot.WebhookSecret, 1, 42, "/start"))
	require.Equal(t, http.StatusOK, deliver(bot.WebhookSecret, 4, 43, "/start"))
	require.Eventually(t, func() bool { return sendCalls.Load() == 5 }, 10*time.Second, 50*time.Millisecond)
	require.Never(t, func() bool {
		var count int
		err := pool.QueryRow(ctx, "SELECT count(*) FROM conversations WHERE tenant_id=$1", owner.TenantID).Scan(&count)
		return err != nil || count != 2 || sendCalls.Load() != 5
	}, 600*time.Millisecond, 50*time.Millisecond)

	_, err = pool.Exec(ctx, `UPDATE conversations
        SET last_message_at = now() - interval '25 hours'
        WHERE tenant_id=$1 AND status='bot'`, owner.TenantID)
	require.NoError(t, err)
	require.NoError(t, platform.Jobs.Enqueue(ctx, closeForWorkflowTest{}, nil))
	require.Eventually(t, func() bool {
		var count int
		err := pool.QueryRow(ctx, `SELECT count(*) FROM conversations
            WHERE tenant_id=$1 AND status='closed' AND closed_at IS NOT NULL`, owner.TenantID).Scan(&count)
		return err == nil && count == 2
	}, 10*time.Second, 50*time.Millisecond)
	require.Equal(t, http.StatusOK, deliver(bot.WebhookSecret, 701, 58, "Проверка прерывания: когда доставка?"))
	nextTelegramEvent(t, started)
	require.Equal(t, http.StatusOK, deliver(bot.WebhookSecret, 702, 58, "Имею в виду после оплаты"))
	nextTelegramEvent(t, interrupted)
	burst := nextTelegramEvent(t, replies)
	require.EqualValues(t, 701, burst.Reply.MessageID)
	require.Contains(t, burst.Text, "два дня")
	require.Equal(t, http.StatusOK, deliver(bot.WebhookSecret, 702, 58, "Имею в виду после оплаты"))
	require.Never(t, func() bool { return len(replies) > 0 }, 400*time.Millisecond, 40*time.Millisecond)
	deliverJSON := func(payload string) {
		t.Helper()
		res := request(http.MethodPost, hook, strings.NewReader(payload), "application/json", bot.WebhookSecret, nil)
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
	}
	inline := func(id int, text string) string {
		t.Helper()
		deliverJSON(fmt.Sprintf(`{"update_id":%d,"inline_query":{"id":"inline-%d","from":{"id":44},"query":%q}}`, id, id, text))
		return nextTelegramEvent(t, queries)
	}
	require.NotContains(t, inline(100, "доставка"), "Доставка занимает два дня", "unpublished documents are not shared")
	publication := "/api/documents/" + ready.String() + "/publication"
	publishRequest := func(actor *kernel.Identity) int {
		return request(http.MethodPatch, publication, strings.NewReader(`{"published":true}`), "application/json", "", actor).Code
	}
	require.Equal(t, http.StatusForbidden, publishRequest(&operator))
	require.Equal(t, http.StatusNotFound, publishRequest(&other))
	require.Equal(t, http.StatusNoContent, publishRequest(&owner))
	require.Contains(t, inline(101, "доставка"), "Доставка занимает два дня")
	deliverJSON(`{"update_id":102,"guest_message":{"message_id":31,"date":1700000000,"guest_query_id":"guest-test","from":{"id":44},"chat":{"id":-42,"type":"group"},"text":"@closer_test_bot доставка"}}`)
	guest := nextTelegramEvent(t, queries)
	require.Contains(t, guest, `"guest_query_id":"guest-test"`)
	require.Contains(t, guest, "Доставка занимает два дня")

	deliverJSON(`{"update_id":110,"message":{"message_id":31,"message_thread_id":12,"is_topic_message":true,"date":1700000000,"from":{"id":44},"chat":{"id":-42,"type":"supergroup"},"text":"обращение к участникам"}}`)
	deliverJSON(`{"update_id":111,"message":{"message_id":32,"message_thread_id":12,"is_topic_message":true,"date":1700000000,"from":{"id":44},"chat":{"id":-42,"type":"supergroup"},"text":"/ask@another_bot доставка"}}`)
	deliverJSON(`{"update_id":112,"message":{"message_id":33,"message_thread_id":12,"is_topic_message":true,"date":1700000000,"from":{"id":44},"chat":{"id":-42,"type":"supergroup"},"text":"/ask@closer_test_bot сколько идёт доставка?"}}`)
	group := nextTelegramEvent(t, replies)
	require.Equal(t, int64(-42), group.ChatID)
	require.Equal(t, int64(33), group.Reply.MessageID)
	require.Equal(t, int64(12), group.ThreadID)
	require.Contains(t, group.Text, "Доставка занимает два дня")

	deliverJSON(`{"update_id":120,"message":{"message_id":41,"date":1700000000,"from":{"id":44},"chat":{"id":44,"type":"private"},"document":{"file_id":"telegram_document","file_name":"private.txt","file_size":74}}}`)
	received := nextTelegramEvent(t, replies)
	require.Equal(t, int64(44), received.ChatID)
	require.Contains(t, received.Text, "Файл принят")
	var privateID uuid.UUID
	require.Eventually(t, func() bool {
		return pool.QueryRow(ctx, `SELECT id FROM documents WHERE telegram_bot_id=$1 AND telegram_user_id=44 AND status='ready'`, bot.ID).Scan(&privateID) == nil
	}, 12*time.Second, 50*time.Millisecond)
	docsForOwner := request(http.MethodGet, "/api/documents", nil, "", "", &owner)
	require.NotContains(t, docsForOwner.Body.String(), "private.txt")
	require.NotContains(t, sandbox(&owner).Body.String(), "private.txt")
	require.NotContains(t, inline(121, "91827"), "91827")
	require.Equal(t, http.StatusNotFound, request(http.MethodDelete, "/api/documents/"+privateID.String(), nil, "", "", &owner).Code)

	require.Equal(t, http.StatusOK, deliver(bot.WebhookSecret, 122, 45, "/doc Какой код?"))
	otherChat := nextTelegramEvent(t, replies)
	require.Equal(t, int64(45), otherChat.ChatID)
	require.NotContains(t, otherChat.Text, "91827")
	require.Equal(t, http.StatusOK, deliver(bot.WebhookSecret, 123, 44, "/files"))
	require.Contains(t, nextTelegramEvent(t, replies).Text, "1 фрагм.")
	deliverJSON(`{"update_id":124,"message":{"message_id":42,"date":1700000000,"from":{"id":44},"chat":{"id":44,"type":"private"},"text":"Какой код?","reply_to_message":{"message_id":41,"from":{"id":5432198,"is_bot":true},"text":"📎 Файл принят\n\nprivate.txt"}}}`)
	require.Contains(t, nextTelegramEvent(t, replies).Text, "91827")
	require.Equal(t, http.StatusOK, deliver(bot.WebhookSecret, 125, 44, "/forget "+privateID.String()[:8]))
	require.Contains(t, nextTelegramEvent(t, replies).Text, "Файл удалён")
	var docsRemaining int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM documents WHERE id=$1", privateID).Scan(&docsRemaining))
	require.Zero(t, docsRemaining)

	require.Equal(t, http.StatusOK, deliver(bot.WebhookSecret, 126, 44, "/testfiles"))
	pack := nextTelegramEvent(t, albums)
	require.Equal(t, "44", pack.ChatID)
	require.Contains(t, pack.Caption, "<b>🧪 Набор для проверки CloserAI</b>")
	require.Contains(t, pack.Contents["CloserAI-delivery.txt"], "349 рублей")
	require.Contains(t, pack.Contents["CloserAI-returns.md"], "14 календарных дней")
	require.Contains(t, pack.Contents["CloserAI-guide.html"], "<title>Что спросить у CloserAI</title>")

	suite := supportFixture{t: t, pool: pool, bot: bot.ID, owner: owner, operator: operator, other: other, request: request, replies: replies,
		send: func(id, chat int64, text string) int { return deliver(bot.WebhookSecret, id, chat, text) }, update: 1000}
	suite.tick = func() error { return platform.Jobs.Enqueue(ctx, supportTick{}, nil) }
	verify := func(name string, run func()) {
		if !t.Run(name, func(st *testing.T) { suite.t = st; run() }) {
			t.FailNow()
		}
		suite.t = t
	}
	verify("restricted agent tools", func() { suite.dataTools(modules.Support) })
	verify("waitlist release and private Telegram booking", func() { suite.calendar(deliverJSON) })
	verify("concurrent slot release and offer expiry", suite.bookingRaces)
	verify("verified orders handoff reminders and approved knowledge gaps", suite.desk)
	verify("branch context incident subscriptions and guided diagnostics", suite.guides)
	verify("voice corrections and bidirectional translation", func() { suite.languages(func(value string) { spoken.Store(value) }, speechCalls.Load, deliverJSON) })
	verify("policy isolation automatic boundary checks and promotion", func() { suite.policy(ready) })
	verify("pilot desk and cost", func() { suite.pilot(router, cfg.JWTSecret, upload) })
	t.Run("return request through Telegram and the operator desk", func(t *testing.T) {
		update := int64(200)
		ask := func(chat int64, text string) string {
			t.Helper()
			update++
			require.Equal(t, http.StatusOK, deliver(bot.WebhookSecret, update, chat, text))
			reply := nextTelegramEvent(t, replies)
			require.Equal(t, chat, reply.ChatID)
			return reply.Text
		}
		require.Contains(t, ask(51, "Мне не нужен оператор, сколько занимает доставка?"), "Доставка занимает три дня")
		require.Contains(t, ask(51, "Хочу вернуть товар"), "номер заказа")
		require.Contains(t, ask(51, "A-123"), "причину")
		require.Contains(t, ask(51, "Не подошёл размер"), "Проверьте заявку")
		require.Contains(t, ask(51, "Изменить номер заказа"), "номер заказа")
		review := ask(51, "A-789")
		require.Contains(t, review, "A-789")
		require.Contains(t, review, "Не подошёл размер")
		receipt := ask(51, "✅ Подтвердить заявку")
		var convID uuid.UUID
		var number int64
		require.NoError(t, pool.QueryRow(ctx, `SELECT r.conversation_id, r.number FROM return_requests r
			JOIN conversations c ON c.id=r.conversation_id WHERE c.tenant_id=$1 AND r.step='submitted'`, owner.TenantID).Scan(&convID, &number))
		label := fmt.Sprintf("Заявка на возврат №%d", number)
		require.Contains(t, receipt, label)
		// Telegram redelivers the same update, then the customer taps again.
		require.Equal(t, http.StatusOK, deliver(bot.WebhookSecret, update, 51, "✅ Подтвердить заявку"))
		require.Contains(t, ask(51, "✅ Подтвердить заявку"), label)
		var notes int
		require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM messages WHERE conversation_id=$1 AND sender='system' AND text LIKE $2", convID, label+"%").Scan(&notes))
		require.Equal(t, 1, notes)
		path := "/api/conversations/" + convID.String()
		list := request(http.MethodGet, "/api/conversations?status=waiting_operator", nil, "", "", &operator)
		require.Contains(t, list.Body.String(), convID.String())
		detail := request(http.MethodGet, path, nil, "", "", &operator)
		require.Contains(t, detail.Body.String(), label+`\nЗаказ: A-789\nПричина: Не подошёл размер`)
		require.Equal(t, http.StatusNotFound, request(http.MethodPost, path+"/take", nil, "", "", &other).Code)
		require.NotContains(t, ask(52, "/status"), label)
		require.Contains(t, ask(51, "/cancel"), label)
		require.Equal(t, http.StatusNoContent, request(http.MethodPost, path+"/take", nil, "", "", &operator).Code)
		require.Contains(t, ask(51, "/status"), "в работе у специалиста")
		require.Equal(t, http.StatusNoContent, request(http.MethodPost, path+"/release", nil, "", "", &operator).Code)
		require.Contains(t, ask(51, "/status"), "ждёт специалиста")
		require.Equal(t, http.StatusNoContent, request(http.MethodPost, path+"/close", nil, "", "", &owner).Code)
		afterClose := ask(51, "/status")
		require.Contains(t, afterClose, label)
		require.Contains(t, afterClose, "обращение закрыто")
		require.Contains(t, ask(51, "/return"), "номер заказа")
		require.Contains(t, ask(51, "/cancel"), "Заявка не отправлена")

		// Two distinct button taps may run on separate River workers.
		require.Contains(t, ask(53, "/return"), "номер заказа")
		require.Contains(t, ask(53, "C-500"), "причину")
		require.Contains(t, ask(53, "Повреждена упаковка"), "Проверьте заявку")
		var taps sync.WaitGroup
		results := make(chan int, 2)
		for _, id := range []int64{update + 1, update + 2} {
			taps.Go(func() { results <- deliver(bot.WebhookSecret, id, 53, "✅ Подтвердить заявку") })
		}
		taps.Wait()
		require.Equal(t, http.StatusOK, <-results)
		require.Equal(t, http.StatusOK, <-results)
		require.Contains(t, nextTelegramEvent(t, replies).Text, "Заявка на возврат №")
		require.Eventually(t, func() bool {
			var forms, notes, inputs int
			err := pool.QueryRow(ctx, `SELECT count(DISTINCT r.number),
				count(m.id) FILTER (WHERE m.sender='system' AND m.text LIKE 'Заявка на возврат №%'),
				count(m.id) FILTER (WHERE m.sender='customer' AND m.text='✅ Подтвердить заявку')
				FROM return_requests r JOIN conversations c ON c.id=r.conversation_id
				JOIN messages m ON m.conversation_id=c.id
				WHERE c.tenant_id=$1 AND r.order_number='C-500' AND r.step='submitted'`, owner.TenantID).Scan(&forms, &notes, &inputs)
			return err == nil && forms == 1 && notes == 1 && inputs == 2
		}, 10*time.Second, 50*time.Millisecond)
	})
 verify("operator workspace, site visitors and lifecycle",func(){suite.workspace(router)})
}

func nextTelegramEvent[T any](t *testing.T, events <-chan T) T {
	t.Helper()
	select {
	case item := <-events:
		return item
	case <-time.After(12 * time.Second):
		t.Fatal("Telegram event was not received")
		var zero T
		return zero
	}
}

type closeForWorkflowTest struct{}

func (closeForWorkflowTest) Kind() string { return "close_inactive_conversations" }

func createWorkflowActor(t *testing.T, pool *pgxpool.Pool, tenant uuid.UUID, role kernel.Role) kernel.Identity {
	t.Helper()
	ctx := context.Background()
	if tenant == uuid.Nil {
		require.NoError(t, pool.QueryRow(ctx, "INSERT INTO tenants (name) VALUES ('workflow test') RETURNING id").Scan(&tenant))
		t.Cleanup(func() { _, _ = pool.Exec(ctx, "DELETE FROM tenants WHERE id=$1", tenant) })
	}
	var userID uuid.UUID
	email := uuid.NewString() + "@workflow.invalid"
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO users (tenant_id,email,password_hash,role,email_verified_at)
        VALUES ($1,$2,'test',$3,now()) RETURNING id`, tenant, email, role).Scan(&userID))
	return kernel.Identity{UserID: userID, TenantID: tenant, Role: role, EmailVerified: true}
}

type telegramReply struct {
	Markup struct {
		Inline [][]struct {
			Text string `json:"text"`
			Data string `json:"callback_data"`
		} `json:"inline_keyboard"`
	} `json:"reply_markup"`
	ChatID   int64  `json:"chat_id"`
	Text     string `json:"text"`
	ThreadID int64  `json:"message_thread_id"`
	Reply    struct {
		MessageID int64 `json:"message_id"`
	} `json:"reply_parameters"`
}
