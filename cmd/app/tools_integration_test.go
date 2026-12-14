package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"

	"closerai/internal/kernel"
	"closerai/internal/platform/lookup"
	"closerai/internal/support"
	"github.com/stretchr/testify/require"
)

func (f *supportFixture) dataTools(s *support.Service) {
	t := f.t
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "shop.db")
	source, err := sql.Open("sqlite", path)
	require.NoError(t, err)
	defer source.Close()
	_, err = source.Exec(`CREATE TABLE orders (telegram_id INTEGER, shop TEXT, reference TEXT, status TEXT, passport TEXT);
 INSERT INTO orders VALUES (851,'north','C-155','SEALED-851','private-passport'),(852,'north','C-155','SEALED-852','other-private'),(851,'south','C-155','another-shop','secret')`)
	require.NoError(t, err)
	spec := lookup.Spec{Tenant: f.owner.TenantID, Bot: f.bot, Driver: "sqlite", Source: "CLOSER_SOURCE_DEMO", Table: "orders", Customer: "telegram_id", Scope: "shop", ScopeValue: "north", Reference: "reference", Fields: []string{"status"}, Code: "parcel", Title: "Доставка заказа", Phrases: []string{"Где мой заказ", "Проверить доставку"}}
	data, err := json.Marshal([]lookup.Spec{spec})
	require.NoError(t, err)
	manifest := filepath.Join(dir, "tools.json")
	require.NoError(t, os.WriteFile(manifest, data, 0600))
	t.Setenv(spec.Source, path)
	catalog, err := lookup.Load(manifest)
	require.NoError(t, err)
	s.Tools = catalog

	const route = "/tools/parcel"
	const enable = `{"enabled":true}`
	f.api(f.other, "GET", "/tools", "", 404)
	f.api(f.operator, "GET", "/tools", "", 403)
	f.api(f.operator, "PUT", route, enable, 403)
	f.api(f.other, "PUT", route, enable, 404)
	f.api(f.owner, "PUT", "/tools/staff", enable, 404)
	f.api(f.owner, "PUT", route, `{"enabled":true,"fields":["passport"]}`, 400)
	state := f.api(f.owner, "GET", "/tools", "", 200)
	require.Contains(t, state, `"enabled":false`)
	for _, key := range []string{"north", "orders", dir, "telegram_id", "passport"} {
		require.NotContains(t, state, key)
	}
	require.Contains(t, f.ask(851, "/lookup parcel C-155"), "недоступен")
	require.Contains(t, f.api(f.owner, "PUT", route, enable, 200), `"enabled":true`)
	first := f.ask(851, "Где мой заказ №C-155?")
	require.Contains(t, first, "SEALED-851")
	for _, key := range []string{"private-passport", "SEALED-852", "another-shop"} {
		require.NotContains(t, first, key)
	}
	require.Contains(t, f.ask(852, "/lookup parcel C-155"), "SEALED-852")
	require.Contains(t, f.ask(853, "Проверить доставку C-155"), "Не удалось найти")
	require.Contains(t, f.ask(851, "/lookup parcel C-155 OR 1=1"), "Формат запроса")
	require.Contains(t, f.ask(851, "/lookup parcel"), "Формат запроса")
	var count int
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT count(*) FROM messages WHERE text LIKE '%SEALED-%'`).Scan(&count))
	require.Zero(t, count)
	c := kernel.SupportChat{BotID: f.bot, TenantID: f.owner.TenantID, ChatID: 851, Status: kernel.StatusBot}
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT id FROM customers WHERE tenant_id=$1 AND tg_user_id=851`, c.TenantID).Scan(&c.CustomerID))
	queued, err := s.Handle(ctx, c, "Проверить доставку C-155")
	require.NoError(t, err)
	require.NotEmpty(t, queued.Lookup)
	c.ChatID = 852
	result, err := s.ResolveLookup(ctx, c, "Проверить доставку C-155", queued.Lookup)
	require.NoError(t, err)
	require.NotContains(t, result, "SEALED")
	c.ChatID = 851
	f.api(f.owner, "PUT", route, `{"enabled":false}`, 200)
	result, err = s.ResolveLookup(ctx, c, "Проверить доставку C-155", queued.Lookup)
	require.NoError(t, err)
	require.Contains(t, result, "недоступен")
	require.Contains(t, f.ask(851, "/lookup parcel C-155"), "недоступен")
}
