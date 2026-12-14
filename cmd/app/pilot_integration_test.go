package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"closerai/internal/auth/infra/security"
	"closerai/internal/kernel"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func demoCost(input string) (string, bool) {
	var payload struct {
		Question string
		Sources  []struct{ Text string }
	}
	if json.Unmarshal([]byte(input), &payload) != nil {
		return "", false
	}
	m := regexp.MustCompile(`[456][0-9]{3}`).FindString(payload.Question)
	amount, err := strconv.Atoi(m)
	if err != nil {
		return "", false
	}
	for i, s := range payload.Sources {
		if !strings.Contains(s.Text, "349 рублей") {
			continue
		}
		threshold := 5000
		if strings.Contains(s.Text, "6 000") {
			threshold = 6000
		}
		if strings.Contains(s.Text, "свыше") {
			threshold++
		}
		text := "Курьерская доставка бесплатна."
		if amount < threshold {
			text = "Курьерская доставка стоит 349 ₽."
		}
		return fmt.Sprintf("%s [%d]", text, i+1), true
	}
	return "", false
}

func (f *supportFixture) pilot(router http.Handler, secret string, upload func(string, string) uuid.UUID) {
	t := f.t
	ctx := context.Background()
	data, err := os.ReadFile("../../testdata/manual/delivery.txt")
	require.NoError(t, err)
	doc := upload("Север.txt", string(data))
	require.Eventually(t, func() bool {
		var ready bool
		return f.pool.QueryRow(ctx, "SELECT status='ready' FROM documents WHERE id=$1", doc).Scan(&ready) == nil && ready
	}, 10*time.Second, 100*time.Millisecond)
	question := "Сколько стоит курьерская доставка на 5999 ₽?"
	require.Contains(t, f.ask(701, question), "бесплатна")
	var id int64
	var conv, episode uuid.UUID
	require.Eventually(t, func() bool {
		return f.pool.QueryRow(ctx, `SELECT a.id,a.conversation_id,e.id FROM support_episodes e JOIN messages a ON a.id=e.answer_id JOIN messages q ON q.id=e.question_id WHERE e.bot_id=$1 AND q.text=$2`, f.bot, question).Scan(&id, &conv, &episode) == nil
	}, 5*time.Second, 100*time.Millisecond)
	f.api(f.operator, "GET", "/report", "", 403)
	f.api(f.other, "GET", "/reviews", "", 404)
	f.api(f.operator, "POST", "/drafts/"+doc.String()+"/publish", "", 403)
	f.api(f.operator, "POST", "/reviews", fmt.Sprintf(`{"category":"fact","message":%d,"conversation":"%s"}`, id, uuid.New()), 404)
	f.api(f.owner, "GET", "/report?days=30&minutes=4&extra=0.5&review=12", "", 200)
	f.api(f.owner, "GET", "/drafts", "", 200)
	if os.Getenv("PILOT_BROWSER") == "1" {
		_, err := f.pool.Exec(ctx, `INSERT INTO bots(id,tenant_id,tg_bot_id,username,token_enc,webhook_secret,is_active)
 VALUES(gen_random_uuid(),$1,hashtextextended($1::uuid::text,0),'second_empty_bot','test','test',false)`, f.owner.TenantID)
		require.NoError(t, err)
		browserPilot(t, router, f.owner, secret)
		require.Contains(t, f.ask(702, question), "349")
	} else {
		f.revisions(doc)
	}
	review := fmt.Sprintf(`{"category":"condition","message":%d,"conversation":"%s"}`, id, conv)
	for range 2 {
		f.api(f.operator, "POST", "/reviews", review, 200)
	}
	require.Contains(t, f.api(f.owner, "GET", "/reviews", "", 200), question)
	f.api(f.operator, "POST", "/classify", fmt.Sprintf(`{"message":%d,"topic":"доставка"}`, id), 200)
	var votes int
	require.NoError(t, f.pool.QueryRow(ctx, "SELECT count(*) FROM support_reviews WHERE message_id=$1 AND author=$2", id, f.operator.UserID).Scan(&votes))
	require.Equal(t, 1, votes)
	require.Contains(t, f.ask(703, "/helped "+episode.String()), "недоступен")
	for range 2 {
		require.Contains(t, f.ask(701, "/helped "+episode.String()), "Спасибо")
	}
	require.Contains(t, f.ask(701, "Курьерская доставка на 4999 ₽?"), "349")
	require.Contains(t, f.ask(701, "/need_staff "+episode.String()), "Специалист")
	require.Contains(t, f.api(f.owner, "GET", "/queue", "", 200), conv.String())
	require.Equal(t, 204, f.request("POST", "/api/conversations/"+conv.String()+"/take", nil, "application/json", "", &f.operator).Code)
	var queued, taken, other int
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT count(queued) FILTER(WHERE e.id=$1),count(taken) FILTER(WHERE e.id=$1),count(queued) FILTER(WHERE e.id<>$1) FROM support_episodes e JOIN messages m ON m.id=e.question_id WHERE m.conversation_id=$2`, episode, conv).Scan(&queued, &taken, &other))
	require.Equal(t, []int{1, 1, 0}, []int{queued, taken, other})
}
func browserPilot(t *testing.T, router http.Handler, owner kernel.Identity, secret string) {
	token, err := security.NewJWT(secret).Issue(owner)
	require.NoError(t, err)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("Authorization", "Bearer "+token)
		router.ServeHTTP(w, r)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "../../testdata/pilot/browser.cjs", server.URL)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	require.NoError(t, err)
}

func (f *supportFixture) revisions(base uuid.UUID) {
	t := f.t
	ctx := context.Background()
	scope := func(id uuid.UUID) string { return fmt.Sprintf(`{"dedicated":true,"documents":["%s"]}`, id) }
	f.api(f.operator, "POST", "/scope", scope(base), 403)
	f.api(f.owner, "POST", "/scope", scope(uuid.New()), 409)
	f.api(f.owner, "POST", "/scope", scope(base), 200)
	require.Contains(t, f.api(f.owner, "GET", "/scope", "", 200), base.String())
	draft := func() string {
		var buf bytes.Buffer
		form := multipart.NewWriter(&buf)
		require.NoError(t, form.WriteField("auto_check", "false"))
		part, err := form.CreateFormFile("file", "new.txt")
		require.NoError(t, err)
		data, err := os.ReadFile("../../testdata/pilot/delivery-6000.txt")
		require.NoError(t, err)
		_, err = part.Write(data)
		require.NoError(t, err)
		require.NoError(t, form.Close())
		r := f.request("POST", "/api/support/"+f.bot.String()+"/policies/"+base.String()+"/drafts", &buf, form.FormDataContentType(), "", &f.owner)
		require.Equal(t, 200, r.Code, r.Body.String())
		var v struct {
			ID string `json:"draft_id"`
		}
		require.NoError(t, json.Unmarshal(r.Body.Bytes(), &v))
		return v.ID
	}
	check := func(id, expected string) {
		path := "/drafts/" + id
		get := func() string { return f.api(f.owner, "GET", path, "", 200) }
		require.Eventually(t, func() bool { return strings.Contains(get(), `"index_status":"ready"`) }, 10*time.Second, 100*time.Millisecond)
		hint := ""
		if strings.Contains(expected, "бесплатна") {
			hint = `"expected":"бесплатна",`
		}
		input := `{"cases":[{"question":"Доставка на 5999 ₽?",` + hint + `"expectation":{"mode":"answer","source":"` + id + `",` + expected + `}}]}`
		f.api(f.owner, "POST", path+"/check", input, 200)
		require.Eventually(t, func() bool { return strings.Contains(get(), `"verdict":"pass"`) }, 10*time.Second, 100*time.Millisecond)
		var n int
		count := func() int {
			require.NoError(t, f.pool.QueryRow(ctx, "SELECT count(*) FROM model_attempts WHERE bot_id=$1 AND purpose IN ('before','after')", f.bot).Scan(&n))
			return n
		}
		before := count()
		f.api(f.owner, "POST", path+"/check", input, 200)
		_ = get()
		require.Equal(t, before, count())
		// Simulate a stopped worker with the successful first half already committed.
		_, err := f.pool.Exec(ctx, "UPDATE support_policy_checks SET after_answer=NULL,state='running',updated_at=now()-interval '11 minutes' WHERE draft_id=$1", id)
		require.NoError(t, err)
		require.Contains(t, get(), `"verdict":"failed"`)
		f.api(f.owner, "POST", path+"/check", input, 200)
		require.Eventually(t, func() bool { return strings.Contains(get(), `"verdict":"pass"`) }, 10*time.Second, 100*time.Millisecond)
		require.Equal(t, before+1, count())
	}
	a, b := draft(), draft()
	for _, id := range []string{a, b} {
		check(id, `"amount":"349","unit":"₽"`)
	}
	require.Contains(t, f.ask(705, "Доставка на 5999 ₽?"), "бесплатна")
	codes := make(chan int, 2)
	for _, id := range []string{a, b} {
		go func() {
			r := f.request("POST", "/api/support/"+f.bot.String()+"/drafts/"+id+"/publish", nil, "application/json", "", &f.owner)
			codes <- r.Code
		}()
	}
	require.ElementsMatch(t, []int{200, 409}, []int{<-codes, <-codes})
	require.Contains(t, f.ask(706, "Доставка на 5999 ₽?"), "349")
	var winner string
	require.NoError(t, f.pool.QueryRow(ctx, "SELECT id::text FROM documents WHERE id IN ($1,$2) AND revision_state='active'", a, b).Scan(&winner))
	var restored struct {
		ID string `json:"draft_id"`
	}
	require.NoError(t, json.Unmarshal([]byte(f.api(f.owner, "POST", "/drafts/"+winner+"/restore", "", 200)), &restored))
	path := "/drafts/" + restored.ID
	f.api(f.owner, "POST", path+"/publish", "", 409)
	check(restored.ID, `"forbidden":"349 ₽","start":"бесплатна","amount":"","unit":""`)
	f.api(f.owner, "POST", path+"/publish", "", 200)
	require.Contains(t, f.ask(707, "Доставка на 5999 ₽?"), "бесплатна")
	f.api(f.owner, "POST", "/scope", `{"dedicated":true,"documents":[]}`, 200)
	require.Contains(t, f.ask(708, "Доставка на 5999 ₽?"), "специалист")
	f.api(f.owner, "POST", "/scope", `{"dedicated":false}`, 200)
}
