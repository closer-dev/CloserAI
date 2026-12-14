package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"closerai/internal/kernel"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

type supportFixture struct {
	tick                   func() error
	t                      *testing.T
	pool                   *pgxpool.Pool
	bot                    uuid.UUID
	owner, operator, other kernel.Identity
	request                func(string, string, io.Reader, string, string, *kernel.Identity) *httptest.ResponseRecorder
	send                   func(int64, int64, string) int
	replies                <-chan telegramReply
	update                 int64
}

func (f *supportFixture) api(actor kernel.Identity, method, path, body string, code int) string {
	f.t.Helper()
	r := f.request(method, "/api/support/"+f.bot.String()+path, strings.NewReader(body), "application/json", "", &actor)
	require.Equal(f.t, code, r.Code, r.Body.String())
	return r.Body.String()
}
func (f *supportFixture) receive(chat int64) string {
	f.t.Helper()
	r := nextTelegramEvent(f.t, f.replies)
	require.Equal(f.t, chat, r.ChatID, r.Text)
	return r.Text
}
func (f *supportFixture) ask(chat int64, text string) string {
	f.t.Helper()
	f.update++
	require.Equal(f.t, 200, f.send(f.update, chat, text))
	return f.receive(chat)
}
func (f *supportFixture) calendar(deliverJSON func(string)) {
	t := f.t
	data := `{"title":"Запись к мастеру","zone":"Europe/Moscow"}`
	f.api(f.other, "PUT", "/calendars/master", data, 404)
	f.api(f.operator, "PUT", "/calendars/master", data, 403)
	f.api(f.owner, "PUT", "/calendars/master", data, 200)
	start := time.Now().UTC().AddDate(0, 0, 2).Truncate(24 * time.Hour)
	slot := func(hour int, available bool, code int) {
		f.api(f.owner, "PUT", "/calendars/master/slots", fmt.Sprintf(`{"starts_at":%q,"available":%t}`, start.Add(time.Duration(hour)*time.Hour).Format(time.RFC3339), available), code)
	}
	slot(9, true, 200)
	slot(16, false, 200) // noon and 19:00 in Moscow
	require.Contains(t, f.ask(71, "Мне нужна запись после шести вечера"), "Вы в листе ожидания")
	require.Contains(t, f.ask(72, "/wait master 18:00"), "Вы в листе ожидания")
	slot(16, true, 200)
	offer := nextTelegramEvent(t, f.replies)
	require.Equal(t, int64(71), offer.ChatID)
	require.Contains(t, offer.Text, "19:00")
	require.Equal(t, "Забронировать", offer.Markup.Inline[0][0].Text)
	action := offer.Markup.Inline[0][0].Data
	var id uuid.UUID
	require.NoError(t, f.pool.QueryRow(context.Background(), "SELECT id FROM support_offers WHERE state='offered'").Scan(&id))
	require.Contains(t, f.ask(72, "/book "+id.String()), "не найдено")
	f.update++
	deliverJSON(fmt.Sprintf(`{"update_id":%d,"callback_query":{"id":"cb-%d","from":{"id":71,"first_name":"test"},"message":{"message_id":8041,"date":1700000000,"chat":{"id":71,"type":"private"}},"data":%q}}`, f.update, f.update, action))
	require.Contains(t, f.receive(71), "Запись подтверждена")
	require.Contains(t, f.ask(71, "/book "+id.String()), "Запись подтверждена")
	slot(16, false, 409)
	var list []map[string]any
	require.NoError(t, json.Unmarshal([]byte(f.api(f.operator, "GET", "/calendars/master/slots", "", 200)), &list))
	require.Len(t, list, 2)
	require.Equal(t, "booked", list[1]["state"])
	require.Contains(t, f.ask(71, "/wait"), "Запись:")
	// Cancellation and the next offer are committed together; either Telegram
	// delivery can finish first.
	f.update++
	require.Equal(t, 200, f.send(f.update, 71, "/unbook "+id.String()))
	got := map[int64]string{}
	for range 2 {
		r := nextTelegramEvent(t, f.replies)
		got[r.ChatID] = r.Text
	}
	require.Contains(t, got[71], "Отменено")
	require.Contains(t, got[72], "19:00")
	require.Contains(t, f.ask(72, "/unwait master"), "отменено")
}

func (f *supportFixture) desk() {
	t := f.t
	const data = `{"status":"Передан курьеру","tracking":"TR-15267","expected":"завтра","revision":2}`
	f.api(f.owner, "PUT", "/orders/ABC-1", data, 200)
	f.api(f.owner, "PUT", "/orders/ABC-1", data, 200)
	f.api(f.owner, "PUT", "/orders/ABC-1", strings.Replace(data, `"revision":2`, `"revision":1`, 1), 409)
	require.NotContains(t, f.ask(75, "Где мой заказ?"), "TR-15267")
	link := func(path string, actor kernel.Identity) string {
		var v struct {
			URL string `json:"url"`
		}
		require.NoError(t, json.Unmarshal([]byte(f.api(actor, "POST", path, "", 200)), &v))
		_, token, ok := strings.Cut(v.URL, "?start=")
		require.True(t, ok)
		return "/start " + token
	}
	claim := link("/orders/ABC-1/access", f.owner)
	require.Contains(t, f.ask(75, claim), "TR-15267")
	require.Contains(t, f.ask(76, claim), "недействительна")
	require.NotContains(t, f.ask(76, "/orders"), "ABC-1")
	require.Contains(t, f.ask(75, "Где мой заказ?"), "Передан курьеру")
	require.Contains(t, f.ask(75, "Когда придёт мой заказ?"), "TR-15267")
	require.Contains(t, f.ask(76, "когда придет мой заказ"), "личную ссылку")
	staff := link("/staff/access", f.operator)
	require.Contains(t, f.ask(77, staff), "подключены")
	f.api(f.owner, "PUT", "/desk", `{"remind_minutes":1}`, 200)
	require.Contains(t, f.ask(78, "Как продлить хранение заказа 983745?"), "специалист")
	require.Contains(t, f.ask(79, "Можно продлить хранение на неделю?"), "специалист")
	queue := f.api(f.operator, "GET", "/queue", "", 200)
	require.Contains(t, queue, "продлить хранение")
	var id string
	require.Eventually(t, func() bool {
		var topics []struct {
			ID    string `json:"id"`
			Count int    `json:"occurrences"`
		}
		raw := f.api(f.owner, "GET", "/gaps", "", 200)
		require.NotContains(t, raw, "983745")
		if json.Unmarshal([]byte(raw), &topics) != nil || len(topics) != 1 || topics[0].Count != 2 {
			return false
		}
		id = topics[0].ID
		return true
	}, 12*time.Second, 100*time.Millisecond)
	f.api(f.operator, "POST", "/gaps/"+id+"/approve", `{"answer":"только по договоренности"}`, 403)
	ownerLink := link("/staff/access", f.owner)
	require.Contains(t, f.ask(81, ownerLink), "подключены")
	require.NoError(t, f.tick())
	require.Contains(t, f.receive(81), "Вопросы без ответа")
	f.api(f.owner, "DELETE", "/staff/access", "", 200)
	answer := `{"answer":"Продление хранения на неделю согласуется с пунктом выдачи."}`
	f.api(f.owner, "POST", "/gaps/"+id+"/edit", strings.Replace(answer, "answer", "proposed", 1), 200)
	var drafts int
	require.NoError(t, f.pool.QueryRow(context.Background(), "SELECT count(*) FROM documents WHERE tenant_id=$1 AND filename='approved-faq.md'", f.owner.TenantID).Scan(&drafts))
	require.Zero(t, drafts)
	first := f.api(f.owner, "POST", "/gaps/"+id+"/approve", answer, 200)
	require.JSONEq(t, first, f.api(f.owner, "POST", "/gaps/"+id+"/approve", answer, 200))
	require.NotContains(t, f.api(f.other, "GET", "/gaps", "", 404), id)
	var approved struct {
		Document uuid.UUID `json:"document_id"`
	}
	require.NoError(t, json.Unmarshal([]byte(first), &approved))
	require.NoError(t, f.pool.QueryRow(context.Background(), "SELECT count(*) FROM documents WHERE tenant_id=$1 AND filename='approved-faq.md'", f.owner.TenantID).Scan(&drafts))
	require.Equal(t, 1, drafts)
	require.Eventually(t, func() bool {
		var ready bool
		return f.pool.QueryRow(context.Background(), "SELECT status='ready' FROM documents WHERE id=$1", approved.Document).Scan(&ready) == nil && ready
	}, 12*time.Second, time.Second/10)
	require.Contains(t, f.ask(80, "Как продлить хранение?"), "согласуется с пунктом")
	require.Contains(t, f.ask(75, "/order ABC-1"), "TR-15267")
	require.NotContains(t, f.ask(76, "/order ABC-1"), "TR-15267")
	// Backdate one waiting ticket and trigger the same periodic River worker.
	var conv string
	err := f.pool.QueryRow(context.Background(), `UPDATE support_handoffs SET due_at=now()-interval '1 minute' WHERE conversation_id IN
	(SELECT c.id FROM conversations c JOIN customers cu ON cu.id=c.customer_id WHERE c.bot_id=$1 AND cu.tg_user_id=78) RETURNING conversation_id::text`, f.bot).Scan(&conv)
	require.NoError(t, err)
	require.NoError(t, f.tick())
	require.Contains(t, f.receive(77), strings.ToUpper(conv[:8]))
	require.NoError(t, f.tick())
	f.api(f.operator, "DELETE", "/staff/access", "", 200)
	var leaked int
	require.NoError(t, f.pool.QueryRow(context.Background(), "SELECT count(*) FROM messages WHERE text LIKE '%claim_%' AND text LIKE '/start%'").Scan(&leaked))
	require.Zero(t, leaked)
}

type supportTick struct{}

func (supportTick) Kind() string { return "support.tick" }

func (f *supportFixture) policy(base uuid.UUID) {
	t := f.t
	var buf bytes.Buffer
	form := multipart.NewWriter(&buf)
	part, err := form.CreateFormFile("file", "delivery-next.md")
	require.NoError(t, err)
	_, err = io.WriteString(part, "Доставка бесплатная от 6000 рублей. Срок доставки три дня.")
	require.NoError(t, err)
	require.NoError(t, form.Close())
	url := "/api/support/" + f.bot.String() + "/policies/" + base.String() + "/drafts"
	r := f.request("POST", url, &buf, form.FormDataContentType(), "", &f.owner)
	require.Equal(t, 200, r.Code, r.Body.String())
	var v struct {
		ID uuid.UUID `json:"draft_id"`
	}
	require.NoError(t, json.Unmarshal(r.Body.Bytes(), &v))
	path := "/drafts/" + v.ID.String()
	require.Eventually(t, func() bool { return strings.Contains(f.api(f.owner, "GET", path, "", 200), `"index_status":"ready"`) }, 10*time.Second, time.Second/10)
	require.Eventually(t, func() bool {
		raw := f.api(f.owner, "GET", path, "", 200)
		return strings.Contains(raw, "5999") && strings.Contains(raw, "6001")
	}, 15*time.Second, time.Second/10)
	f.api(f.owner, "POST", path+"/check", `{"cases":[{"question":"Сколько дней занимает доставка?","expected":"несуществующий срок"}]}`, 200)
	f.api(f.owner, "POST", path+"/publish", "", 409)
	require.Eventually(t, func() bool { return strings.Contains(f.api(f.owner, "GET", path, "", 200), `"verdict":"error"`) }, 10*time.Second, 100*time.Millisecond)
	test := `{"cases":[{"question":"Сколько дней занимает доставка?","expected":"три дня"}]}`
	f.api(f.owner, "POST", path+"/check", test, 200)
	var report struct {
		Cases []struct {
			Question string `json:"question"`
			ID       string `json:"id"`
			Run      string `json:"run_id"`
			Verdict  string `json:"verdict"`
			Before   struct {
				Text      string
				Documents []uuid.UUID
			} `json:"before_answer"`
			After struct {
				Text      string
				Documents []uuid.UUID
			} `json:"after_answer"`
			Changed         bool
			State           string
			MatchesExpected *bool `json:"matches_expected"`
		}
	}
	require.Eventually(t, func() bool {
		err := json.Unmarshal([]byte(f.api(f.owner, "GET", path, "", 200)), &report)
		if err != nil || len(report.Cases) != 5 {
			return false
		}
		for _, row := range report.Cases {
			if row.State != "done" || row.Before.Text == "" || row.After.Text == "" {
				return false
			}
		}
		return true
	}, 15*time.Second, time.Second/10)
	idx := -1
	for i, row := range report.Cases {
		if row.Question == "Сколько дней занимает доставка?" {
			idx = i
			break
		}
	}
	require.NotEqual(t, -1, idx)
	row := report.Cases[idx]
	require.NotNil(t, row.MatchesExpected)
	require.True(t, *row.MatchesExpected)
	require.True(t, row.Changed)
	require.Contains(t, row.Before.Text, "два дня")
	require.Contains(t, row.After.Text, "три дня")
	require.NotContains(t, row.Before.Documents, v.ID)
	require.NotContains(t, row.After.Documents, base)
	require.Contains(t, f.ask(82, "Сколько дней занимает доставка?"), "два дня")
	f.api(f.owner, "POST", path+"/publish", "", 409)
	for _, item := range report.Cases {
		t.Logf("check %s %s %s", item.Question, item.Verdict, item.After.Text)
		if item.Verdict == "manual" {
			f.api(f.owner, "POST", path+"/review", `{"check":"`+item.ID+`","run_id":"`+item.Run+`"}`, 200)
		}
	}
	f.api(f.owner, "POST", path+"/publish", "", 200)
	f.api(f.owner, "POST", path+"/publish", "", 200)
	require.Contains(t, f.ask(83, "Сколько дней занимает доставка?"), "три дня")
}
func (f *supportFixture) guides() {
	t := f.t
	f.api(f.owner, "PUT", "/branches/north", `{"title":"Северный","address":"Лесная, 2","hours":"пн–пт до 21:00"}`, 200)
	f.api(f.owner, "PUT", "/branches/south", `{"title":"Южный","address":"Полевая, 1","hours":"ежедневно до 19:00"}`, 200)
	require.Contains(t, f.ask(85, "До скольки можно забрать заказ?"), "Какой филиал")
	require.Contains(t, f.ask(85, "/branch north"), "21:00")
	require.Contains(t, f.ask(85, "По какому адресу филиал?"), "Лесная, 2")
	require.NotContains(t, f.ask(86, "До скольки работаете?"), "21:00")
	v := fmt.Sprintf(`{"title":"Платежи","details":"Платежи временно недоступны","keywords":["карта не проходит","не могу оплатить"],"next_update":%q}`, time.Now().UTC().Add(time.Hour).Format(time.RFC3339))
	var x struct{ ID uuid.UUID }
	require.NoError(t, json.Unmarshal([]byte(f.api(f.owner, "POST", "/incidents", v, 200)), &x))
	for i, q := range []string{"Карта не проходит", "Не могу оплатить"} {
		require.Contains(t, f.ask(87+int64(i), q), "Платежи временно")
	}
	require.Contains(t, f.ask(87, "/watch "+x.ID.String()), "Сообщу")
	require.Contains(t, f.ask(87, "/watch "+x.ID.String()), "Сообщу")
	for range 2 {
		f.api(f.owner, "POST", "/incidents/"+x.ID.String()+"/resolve", `{"resolution":"Оплата снова доступна."}`, 200)
	}
	require.Contains(t, f.receive(87), "Оплата снова доступна")
	require.Contains(t, f.ask(88, "/incidents"), "нет")
	path := "/guides/router"
	g := `{"title":"Роутер","keywords":["роутер не включается"],"start":"power","steps":{"power":{"question":"Индикатор питания горит?","yes":"solved","no":"cable"},"cable":{"question":"После замены кабеля заработало?","yes":"solved","no":"operator"}}}`
	f.api(f.owner, "PUT", path, strings.Replace(g, `"no":"operator"`, `"no":"power"`, 1), 400)
	f.api(f.owner, "PUT", path, g, 200)
	require.Contains(t, f.ask(89, "Роутер не включается"), "модель")
	require.Contains(t, f.ask(89, "ZX-100"), "Индикатор")
	require.Contains(t, f.ask(89, "Нет"), "замены кабеля")
	summary := f.ask(89, "Нет")
	require.Contains(t, summary, "ZX-100")
	require.Contains(t, summary, "Индикатор питания горит? — нет")
	require.Contains(t, summary, "замены кабеля заработало? — нет")
	require.Contains(t, f.api(f.operator, "GET", "/queue", "", 200), "ZX-100")
}

func (f *supportFixture) languages(speak func(string), speechCalls func() int64, deliverJSON func(string)) {
	t := f.t
	var lastVoice string
	voice := func(chat int64, seconds int) string {
		f.update++
		lastVoice = fmt.Sprintf(`{"update_id":%d,"message":{"message_id":%d,"date":1700000000,"from":{"id":%d},"chat":{"id":%d,"type":"private"},"voice":{"file_id":"voice-test","file_unique_id":"voice-u","duration":%d,"file_size":12}}}`, f.update, f.update, chat, chat, seconds)
		deliverJSON(lastVoice)
		return f.receive(chat)
	}
	require.Contains(t, voice(92, 8), "два дня")
	require.EqualValues(t, 1, speechCalls())
	deliverJSON(lastVoice) // Telegram retries the same message.
	speak("Где мой заказ AB-123?")
	require.Contains(t, voice(92, 8), "AB-123")
	require.Contains(t, f.ask(92, "/voice_edit"), "исправленный")
	require.Contains(t, f.ask(92, "Где мой заказ AB-124?"), "AB-124")
	require.Contains(t, f.ask(92, "/voice_ok"), "личную ссылку")
	require.Contains(t, voice(92, 181), "3 минут")
	require.EqualValues(t, 2, speechCalls())
	var observed int
	require.NoError(t, f.pool.QueryRow(context.Background(), "SELECT count(*) FROM model_attempts WHERE bot_id=$1 AND purpose='speech' AND excluded='unpriced_speech' AND cost IS NULL AND estimate IS NULL", f.bot).Scan(&observed))
	require.Equal(t, 2, observed)
	require.Contains(t, f.ask(93, "/language hy"), "армянский")
	require.Contains(t, f.ask(93, "/operator"), "специалиста")
	// In operator mode the customer's original goes to the desk silently.
	f.update++
	require.Equal(t, 200, f.send(f.update, 93, "Որտե՞ղ է պատվեր AB-125?"))
	var conv string
	require.Eventually(t, func() bool {
		return f.pool.QueryRow(context.Background(), `SELECT c.id::text FROM conversations c JOIN customers cu ON cu.id=c.customer_id JOIN messages m ON m.conversation_id=c.id WHERE c.bot_id=$1 AND cu.tg_user_id=93 AND m.text LIKE '%Где заказ AB-125%' AND m.sender='system'`, f.bot).Scan(&conv) == nil
	}, 12*time.Second, time.Second/10)
	path := "/api/conversations/" + conv
	r := f.request("POST", path+"/take", nil, "", "", &f.operator)
	require.Equal(t, 204, r.Code)
	r = f.request("POST", path+"/messages", strings.NewReader(`{"text":"Ваш заказ AB-125 стоит 1500 ₽"}`), "application/json", "", &f.operator)
	require.Equal(t, 201, r.Code, r.Body.String())
	got := f.receive(93)
	require.Contains(t, got, "Ձեր պատվերը")
	require.Contains(t, got, "AB-125")
	require.Contains(t, got, "1500 ₽")
	detail := f.request("GET", path, nil, "", "", &f.operator).Body.String()
	require.Contains(t, detail, "Որտե՞ղ է")
	require.Contains(t, detail, "Ваш заказ AB-125 стоит 1500 ₽")
	r = f.request("POST", path+"/messages", strings.NewReader(`{"text":"сломанный тест AB-125"}`), "application/json", "", &f.operator)
	require.Equal(t, 503, r.Code)
}

func (f *supportFixture) bookingRaces() {
	t := f.t
	f.api(f.owner, "PUT", "/calendars/repair", `{"title":"Ремонт","zone":"Europe/Moscow"}`, 200)
	start := time.Now().UTC().Truncate(24 * time.Hour).Add(90 * time.Hour)
	payload := fmt.Sprintf(`{"starts_at":%q,"available":true}`, start.Format(time.RFC3339))
	for _, chat := range []int64{95, 96} {
		require.Contains(t, f.ask(chat, "/wait repair 00:00"), "Вы в листе ожидания")
	}
	// Concurrent releases of the same time cannot generate two offers.
	results := make(chan int, 2)
	for range 2 {
		go func() {
			r := f.request("PUT", "/api/support/"+f.bot.String()+"/calendars/repair/slots", strings.NewReader(payload), "application/json", "", &f.owner)
			results <- r.Code
		}()
	}
	require.Equal(t, 200, <-results)
	require.Equal(t, 200, <-results)
	old := nextTelegramEvent(t, f.replies)
	require.Equal(t, int64(95), old.ChatID)
	action := strings.TrimPrefix(old.Markup.Inline[0][0].Data, "cw:/book ")
	ctx := context.Background()
	tag, err := f.pool.Exec(ctx, "UPDATE support_offers SET expires_at=now()-interval '1 minute' WHERE id=$1 AND state='offered'", action)
	require.NoError(t, err)
	require.EqualValues(t, 1, tag.RowsAffected())
	require.NoError(t, f.tick())
	fresh := nextTelegramEvent(t, f.replies)
	require.Equal(t, int64(96), fresh.ChatID)
	require.Contains(t, f.ask(95, "/book "+action), "недоступно")
	cmd := strings.TrimPrefix(fresh.Markup.Inline[0][0].Data, "cw:")
	require.Contains(t, f.ask(96, cmd), "подтверждена")
	var booked, expired int
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT count(*) FILTER(WHERE state='booked'),count(*) FILTER(WHERE state='expired') FROM support_offers o JOIN support_slots t ON t.id=o.slot_id JOIN support_calendars c ON c.id=t.calendar_id WHERE c.bot_id=$1 AND c.code='repair'`, f.bot).Scan(&booked, &expired))
	require.Equal(t, 1, booked)
	require.Equal(t, 1, expired)
}
