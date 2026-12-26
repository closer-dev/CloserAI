package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/stretchr/testify/require"
	"time"
)

func (f *supportFixture) pilotCompletion() {
	t, ctx := f.t, context.Background()
	f.api(f.operator, "GET", "/automation", "", 403)
	f.api(f.owner, "PUT", "/automation", `{"learning":true,"alerts":false}`, 200)
	type sample struct{ customer, chat string }
	add := func(i int, question, answer string) sample {
		var v sample
		require.NoError(t, f.pool.QueryRow(ctx, `INSERT INTO customers(tenant_id,tg_user_id) VALUES($1,$2) ON CONFLICT(tenant_id,tg_user_id) DO UPDATE SET first_name=customers.first_name RETURNING id`, f.owner.TenantID, 320000+i).Scan(&v.customer))
		require.NoError(t, f.pool.QueryRow(ctx, `INSERT INTO conversations(tenant_id,bot_id,customer_id,status,closed_at) VALUES($1,$2,$3,'closed',now()) RETURNING id`, f.owner.TenantID, f.bot, v.customer).Scan(&v.chat))
		_, err := f.pool.Exec(ctx, `INSERT INTO messages(conversation_id,sender,text,user_id) VALUES($1,'customer',$2,NULL),($1,'customer','/operator',NULL),($1,'operator',$3,$4)`, v.chat, question, answer, f.operator.UserID)
		require.NoError(t, err)
		return v
	}
	run := func() {
		var start time.Time
		require.NoError(t, f.pool.QueryRow(ctx, "SELECT now()").Scan(&start))
		require.NoError(t, f.tick())
		require.Eventually(t, func() bool {
			var ok bool
			return f.pool.QueryRow(ctx, "SELECT learned_at>=$2 FROM support_automation WHERE bot_id=$1", f.bot, start).Scan(&ok) == nil && ok
		}, 6*time.Second, 50*time.Millisecond)
	}
	q, a := "Когда ваш магазин будет открыт?", "Магазин работает с 9 до 18."
	first := add(1, "Согласуйте замену велосипеда", "Согласовано")
	for i := 0; i < 22; i++ {
		add(1, q, a)
	}
	for i := 2; i <= 4; i++ {
		add(i, q, a)
	}
	add(5, q, "Иван, работаем с 9 до 18, заказ 81234")
	add(6, "Когда откроют мой заказ 12345?", a)
	run()
	view := func() string { return f.api(f.owner, "GET", "/automation", "", 200) }
	require.Contains(t, view(), `"votes":4`)
	require.NotContains(t, view(), `"state":"active"`)
	add(7, "Часы работы магазина?", "С 09:00 до 18:00")
	run()
	require.Contains(t, view(), `"state":"active"`)
	require.Contains(t, view(), "5 клиентов")
	require.NotContains(t, view(), "81234")
	require.Contains(t, f.ask(500071, q), "09:00 до 18:00")
	add(8, q, "с 9 до 17")
	run()
	require.Contains(t, view(), `"state":"conflict"`)
	for i := 20; i < 25; i++ {
		add(i, "Можно ли оплатить картой?", "Да, принимаем карты.")
	}
	run()
	require.Contains(t, view(), `"state":"active"`)
	f.api(f.operator, "POST", "/faq/card/withdraw", "{}", 403)
	f.api(f.owner, "POST", "/faq/card/withdraw", "{}", 200)
	run()
	require.Contains(t, view(), `"state":"withdrawn"`)
	require.NotContains(t, view(), `"state":"active"`)
	route := "/cases/" + first.chat
	found := func(query string) []map[string]any {
		var items []map[string]any
		require.NoError(t, json.Unmarshal([]byte(f.api(f.operator, "GET", route+"/history"+query, "", 200)), &items))
		return items
	}
	require.Len(t, found(""), 21)
	require.Len(t, found("?offset=20"), 3)
	hits := found("?q=ВЕЛОСИПЕДА")
	require.Len(t, hits, 1)
	require.Equal(t, first.chat, hits[0]["id"])
	f.api(f.other, "GET", route+"/history", "", 404)
	var ticket struct{ Number int }
	body := fmt.Sprintf(`{"title":"Замена велосипеда","category":"Обмен","priority":"urgent","conversation_id":%q,"assignee":%q}`, first.chat, f.operator.UserID)
	require.NoError(t, json.Unmarshal([]byte(f.api(f.operator, "POST", "/tickets", body, 200)), &ticket))
	require.Positive(t, ticket.Number)
	require.Contains(t, f.api(f.operator, "GET", "/tickets?mine=1&state=open&q=велосипед", "", 200), "Замена велосипеда")
	require.Contains(t, f.api(f.owner, "GET", route, "", 200), "Замена велосипеда")
	ticketPath := fmt.Sprintf("/tickets/%d", ticket.Number)
	f.api(f.other, "GET", ticketPath, "", 404)
	f.api(f.operator, "PUT", ticketPath, `{"state":"resolved","version":1,"priority":"normal"}`, 400)
	update := `{"state":"resolved","version":1,"priority":"normal","note":"Заменили"}`
	f.api(f.operator, "PUT", ticketPath, update, 200)
	f.api(f.operator, "PUT", ticketPath, update, 409)
	require.Contains(t, f.api(f.owner, "GET", ticketPath, "", 200), "Заменили")
	require.NotContains(t, f.api(f.owner, "GET", "/tickets?state=open", "", 200), "Замена велосипеда")
}
