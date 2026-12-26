package support

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"closerai/internal/platform/db"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestGeneralFAQ(t *testing.T) {
	for _, tc := range []struct{ topic, question, answer, want string }{
		{"hours", "Когда ваш магазин будет открыт?", "Мы работаем с 9 до 19.", "с 09:00 до 19:00."},
		{"hours", "Здравствуйте, часы работы магазина?", "Ежедневно с 9:15 до 18:30.", "Ежедневно с 09:15 до 18:30."},
		{"delivery", "Сколько стоит доставка?", "Доставка стоит 349 рублей", "Стоимость доставки — 349 ₽."},
		{"free", "От какой суммы доставка бесплатная?", "Бесплатная доставка от 3000 ₽", "Бесплатная доставка от 3000 ₽."},
		{"returns", "В какой срок можно вернуть товар?", "В течение 14 дней с момента получения", "Срок возврата — 14 дней с момента получения."},
		{"pickup", "Возможен ли самовывоз?", "Самовывоза нет", "Самовывоз недоступен."},
		{"card", "Можно ли оплатить картой?", "Да, принимаем карты", "Оплата картой доступна."},
	} {
		require.Equal(t, tc.topic, faqTopic(tc.question), tc.question)
		require.Equal(t, tc.want, faqAnswer(tc.topic, tc.answer), tc.answer)
	}
	for _, q := range []string{"Когда ваш магазин будет открыт в Казани?", "Статус заказа #98", "Какие часы работы 8 марта?", "Сколько стоит доставка? +79001234567", "Можно ли оплатить картой 1234?", "Когда откроется мой заказ?"} {
		require.Empty(t, faqTopic(q))
	}
	for _, a := range []string{"С 9 до 18 для Анны", "Позвоните по номеру 88005553535", "Вам скидка 10%", "С 9:85 до 19:30", "По будням с 9 до 17 ежедневно", "С 10 до 9", "С 9 до 18 кроме среды"} {
		require.Empty(t, faqAnswer("hours", a))
	}
}
func TestTone(t *testing.T) {
	o := analyzeTone("Какое безобразие! Срочно ответьте!", []turn{{Role: "customer", Text: "Уже писал"}})
	require.True(t, o.Repeated)
	require.True(t, o.Urgent)
	require.Equal(t, "Резкий тон", o.Tone)
	require.Equal(t, "Недовольство", analyzeTone("Я расстроен", nil).Tone)
	require.Equal(t, "Нейтральный", analyzeTone("Как оформить возврат?", []turn{{Role: "operator", Text: "Это безобразие"}}).Tone)
}
func TestProbeRejectsRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTemporaryRedirect) }))
	defer srv.Close()
	require.Error(t, HTTPProbe(srv.URL, "", "")(context.Background()))
	require.Error(t, HTTPProbe(srv.URL, "x", "test")(context.Background()))
}
func TestMonitorTransitions(t *testing.T) {
	if os.Getenv("TEST_DATABASE_URL") == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, os.Getenv("TEST_DATABASE_URL"))
	require.NoError(t, err)
	defer pool.Close()
	require.NoError(t, db.Migrate(ctx, pool))
	var tenant, bot uuid.UUID
	require.NoError(t, pool.QueryRow(ctx, "INSERT INTO tenants(name) VALUES('probe test') RETURNING id").Scan(&tenant))
	defer pool.Exec(ctx, "DELETE FROM tenants WHERE id=$1", tenant)
	require.NoError(t, pool.QueryRow(ctx, "INSERT INTO bots(tenant_id,tg_bot_id,username,token_enc,webhook_secret) VALUES($1,951753124,'monitor','test','monitor') RETURNING id", tenant).Scan(&bot))
	var failure error
	s := Service{pool: pool, tx: db.NewTxManager(pool), Ops: Operations{Probes: map[string]Probe{"speech": func(context.Context) error { return failure }}}}
	check := func(expected int) {
		require.NoError(t, s.monitor(ctx, bot, tenant))
		var n int
		require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM support_signals WHERE bot_id=$1 AND kind='health'", bot).Scan(&n))
		require.Equal(t, expected, n)
	}
	check(0)
	failure = errors.New("timeout")
	check(1)
	check(1)
	failure = nil
	check(2)
}
