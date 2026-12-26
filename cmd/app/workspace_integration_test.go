package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	"github.com/stretchr/testify/require"
)

func (f *supportFixture) workspace(router http.Handler) {
	t, ctx := f.t, context.Background()
	f.api(f.operator, "GET", "/operations", "", 403)
	f.api(f.other, "GET", "/work", "", 404)
	require.Contains(t, f.api(f.owner, "GET", "/operations", "", 200), `"schema":28`)
	f.api(f.owner, "PUT", "/backup", `{"profile":"untrusted"}`, 400)
	f.api(f.owner, "POST", "/check-live", `{"question":"Сколько стоит доставка?","expected":"349"}`, 200)
	f.api(f.owner, "GET", "/examples", "", 200)
	require.Contains(t, f.api(f.operator, "GET", "/work", "", 200), "C-500")
	var chat string
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT conversation_id FROM return_requests WHERE order_number='C-500' AND step='submitted'`).Scan(&chat))
	req := "/cases/" + chat + "/return"
	f.api(f.operator, "POST", req, `{"from":"new","to":"paid","confirm":true}`, 400)
	goTo := func(from, to string) string { return fmt.Sprintf(`{"from":%q,"to":%q,"confirm":true}`, from, to) }
	f.api(f.operator, "POST", req, goTo("new", "review"), 200)
	f.api(f.operator, "POST", req, goTo("new", "review"), 409)
	f.api(f.operator, "POST", req, goTo("review", "rejected"), 400)
	f.api(f.operator, "POST", req, goTo("review", "approved"), 200)
	f.api(f.operator, "POST", req, goTo("approved", "received"), 200)
	f.api(f.operator, "POST", req, goTo("received", "paid"), 403)
	f.api(f.owner, "POST", req, goTo("received", "paid"), 200)
	f.api(f.owner, "POST", req, goTo("paid", "closed"), 200)
	require.Contains(t, f.api(f.operator, "GET", "/cases/"+chat, "", 200), "paid")
	f.api(f.operator, "PUT", "/widget", `{"enabled":true}`, 403)
	f.api(f.owner, "PUT", "/widget", `{"enabled":true}`, 200)
	var site string
	require.NoError(t, f.pool.QueryRow(ctx, "SELECT public_id FROM support_widgets WHERE bot_id=$1", f.bot).Scan(&site))
	rules := `{"rules":[{"phrase":"Когда открытие","action":"reply","answer":"В девять"}],"test":"когда  ОТКРЫТИЕ","publish":`
	require.Contains(t, f.api(f.owner, "POST", "/flows", rules+"false}", 200), "В девять")
	f.api(f.owner, "POST", "/flows", rules+"true}", 200)
	f.api(f.owner, "POST", "/flows", rules+"true}", 409)
	require.Contains(t, f.api(f.owner, "GET", "/flows", "", 200), "В девять")
	visitor := func(ticket, body string, status int) string {
		t.Helper()
		verb := "GET"
		if body != "" {
			verb = "POST"
		}
		r := httptest.NewRequest(verb, "/api/widget/"+site, strings.NewReader(body))
		r.Header.Set("X-Chat-Ticket", ticket)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		require.Equal(t, status, w.Code, w.Body.String())
		return w.Body.String()
	}
	var session struct{ Ticket string }
	require.NoError(t, json.Unmarshal([]byte(visitor("", `{"text":"Когда открытие"}`, 200)), &session))
	ticket := session.Ticket
	require.NotEmpty(t, ticket)
	visitor("bad", "", 404)
	require.Contains(t, visitor(ticket, "", 200), "В девять")
	visitor(ticket, `{"text":"Сколько стоит доставка?"}`, 200)
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT conversation_id FROM support_visitors WHERE public_id=$1`, site).Scan(&chat))
	require.Contains(t, f.api(f.operator, "GET", "/queue", "", 200), chat)
	path := "/cases/" + chat
	op := func(action, body string, status int) {
		t.Helper()
		r := f.request("POST", "/api/conversations/"+chat+"/"+action, strings.NewReader(body), "application/json", "", &f.operator)
		require.Equal(t, status, r.Code, r.Body.String())
	}
	op("take", "", 204)
	f.api(f.other, "GET", path, "", 404)
	f.api(f.operator, "POST", path+"/notes", `{"text":"служебный текст"}`, 200)
	require.NotContains(t, visitor(ticket, "", 200), "служебный текст")
	var draft struct {
		ID   string
		Last int64
	}
	require.NoError(t, json.Unmarshal([]byte(f.api(f.operator, "POST", path+"/assist", `{"action":"draft"}`, 200)), &draft))
	require.NotZero(t, draft.Last)
	visitor(ticket, `{"text":"Ещё вопрос"}`, 200)
	op("messages", fmt.Sprintf(`{"text":"старый ответ","expected_message":%d}`, draft.Last), 409)
	f.api(f.operator, "POST", path+"/assist/"+draft.ID, `{"decision":"declined"}`, 200)
	op("messages", `{"text":"новый ответ"}`, 201)
	history := visitor(ticket, "", 200)
	require.Contains(t, history, "новый ответ")
	require.NotContains(t, history, "старый ответ")
	var task struct{ ID string }
	require.NoError(t, json.Unmarshal([]byte(f.api(f.operator, "POST", path+"/tasks", fmt.Sprintf(`{"description":"Перезвонить","due_at":%q}`, time.Now().Add(time.Hour).Format(time.RFC3339)), 200)), &task))
	op("close", "", 204)
	require.Contains(t, f.api(f.owner, "GET", "/work", "", 200), task.ID)
	f.api(f.operator, "POST", "/tasks/"+task.ID+"/done", "{}", 200)
	visitor(ticket, `{"text":"Ещё вопрос"}`, 409)
	visitor("", `{"text":"Вопрос без ответа из виджета"}`, 200)
	require.Contains(t, f.api(f.owner, "GET", "/queue", "", 200), "Вопрос без ответа из виджета")
	f.api(f.owner, "PUT", "/widget", `{"enabled":false}`, 200)
	require.NotContains(t, f.api(f.owner, "GET", "/queue", "", 200), "Вопрос без ответа из виджета")
	visitor(ticket, "", 404)
	// Ingest only owner-reviewed plain text. The server never fetches the source.
	page := func(confirm string, status int) {
		var buf bytes.Buffer
		form := multipart.NewWriter(&buf)
		require.NoError(t, form.WriteField("web_source", "https://shop.example/returns"))
		require.NoError(t, form.WriteField("confirm", confirm))
		file, err := form.CreateFormFile("file", "site.txt")
		require.NoError(t, err)
		_, err = file.Write([]byte("Обмен в течение семи дней с момента получения."))
		require.NoError(t, err)
		require.NoError(t, form.Close())
		res := f.request("POST", "/api/support/"+f.bot.String()+"/policies/new/drafts", &buf, form.FormDataContentType(), "", &f.owner)
		require.Equal(t, status, res.Code, res.Body.String())
	}
	page("", 400)
	page("publish", 200)
	var n int
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT count(*) FROM documents WHERE tenant_id=$1 AND web_source='https://shop.example/returns'`, f.owner.TenantID).Scan(&n))
	require.Equal(t, 1, n)
	f.pilotCompletion()
}
