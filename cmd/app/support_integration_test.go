package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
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
func (f *supportFixture) calendar() {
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
	require.Contains(t, f.ask(71, "/wait master 18:00"), "Вы в листе ожидания")
	require.Contains(t, f.ask(72, "/wait master 18:00"), "Вы в листе ожидания")
	slot(16, true, 200)
	require.Contains(t, f.receive(71), "19:00")
	var id uuid.UUID
	require.NoError(t, f.pool.QueryRow(context.Background(), "SELECT id FROM support_offers WHERE state='offered'").Scan(&id))
	require.Contains(t, f.ask(72, "/book "+id.String()), "не найдено")
	require.Contains(t, f.ask(71, "/book "+id.String()), "Запись подтверждена")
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
