package lookup

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func example() Spec {
	return Spec{Tenant: uuid.New(), Bot: uuid.New(), Driver: "postgres", Source: "CLOSER_SOURCE_SHOP", Schema: "public", Table: "orders", Customer: "telegram_id", Scope: "shop", ScopeValue: "north", Reference: "reference", Fields: []string{"status", "amount"}, Code: "order", Title: "Мой заказ", Phrases: []string{"где мой заказ", "статус заказа"}}
}
func TestDocumentedTools(t *testing.T) {
	t.Setenv("CLOSER_SOURCE_ORDERS", "postgres://reader:PASS@db.example.org:5432/shop?sslmode=verify-full")
	t.Setenv("CLOSER_SOURCE_LOYALTY", `{"url":"https://erp.example.org/shop/odata/standard.odata","user":"reader","password":"PASS"}`)
	tools, err := Load("../../../deploy/agent-tools.example.json")
	require.NoError(t, err)
	bot := uuid.MustParse("22222222-2222-4222-8222-222222222222")
	require.Len(t, tools[bot], 2)
	for i, q := range []string{"Где мой заказ №A-123?", "Сколько у меня баллов?"} {
		value, ok := tools[bot][i].Match(q)
		require.True(t, ok)
		require.True(t, tools[bot][i].ValidReference(value))
	}
	t.Setenv("CLOSER_SOURCE_ORDERS", "")
	_, err = Load("../../../deploy/agent-tools.example.json")
	require.ErrorIs(t, err, ErrInvalid)
}

func TestCatalog(t *testing.T) {
	s := example()
	t.Setenv(s.Source, "private-credential")
	path := filepath.Join(t.TempDir(), "tools.json")
	write := func(specs ...Spec) {
		b, err := json.Marshal(specs)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(path, b, 0600))
	}
	write(s)
	c, err := Load(path)
	require.NoError(t, err)
	tool := c[s.Bot][0]
	d, _ := json.Marshal(tool.Description())
	for _, key := range []string{"private-credential", "telegram_id", "orders", "shop", "CLOSER_SOURCE"} {
		require.NotContains(t, string(d), key)
	}
	for _, q := range []string{"Где мой заказ №A-1?", "Подскажите, пожалуйста, где мой заказ A-1?", "Статус заказа № A-1, пожалуйста", "/lookup order A-1", "Статус заказа A-1"} {
		v, ok := tool.Match(q)
		require.True(t, ok)
		require.Equal(t, "A-1", v)
	}
	for _, v := range []string{"", "%", "1 OR 1=1", "-1", "../../orders", "'", "Привет мир", strings.Repeat("x", 49)} {
		require.False(t, tool.ValidReference(v))
	}
	for _, change := range []func(*Spec){
		func(x *Spec) { x.Table = "orders,users" }, func(x *Spec) { x.Fields = []string{"passport"} }, func(x *Spec) { x.Fields = []string{"salary"} }, func(x *Spec) { x.Table = "Сотрудники" },
		func(x *Spec) { x.Fields = []string{"*"} }, func(x *Spec) { x.Customer = "" }, func(x *Spec) { x.ScopeValue = "" }, func(x *Spec) { x.Scope = "telegram_id" },
		func(x *Spec) { x.Source = "DATABASE_URL" }, func(x *Spec) { x.Tenant = uuid.Nil }, func(x *Spec) { x.Bot = uuid.Nil }, func(x *Spec) { x.Schema = "public; --" },
	} {
		bad := s
		change(&bad)
		write(bad)
		_, err = Load(path)
		require.Error(t, err)
	}
	write(s, s)
	_, err = Load(path)
	require.Error(t, err)
	s.Fields = []string{"status"}
	write(s)
	c, err = Load(path)
	require.NoError(t, err)
	require.NotEqual(t, tool.Fingerprint(), c[s.Bot][0].Fingerprint())
	require.NoError(t, os.WriteFile(path, []byte(`[{"sql":"SELECT * FROM employees"}]`), 0600))
	_, err = Load(path)
	require.Error(t, err)
}

func TestSQLServerStatement(t *testing.T) {
	s := example()
	s.Driver = "sqlserver"
	s.Schema = "dbo"
	tool, err := compile(s, "dsn")
	require.NoError(t, err)
	require.Equal(t, "SELECT TOP (2) [telegram_id], [shop], [reference], [status], [amount] FROM [dbo].[orders] WHERE [telegram_id] = @p1 AND [shop] = @p2 AND [reference] = @p3", tool.statement())
}

func TestSQL(t *testing.T) {
	for _, tc := range []struct{ driver, db, schema string }{
		{"sqlite", "sqlite", ""}, {"postgres", "pgx", "public"}, {"mysql", "mysql", "demo"}, {"mariadb", "mysql", "demo"}, {"sqlserver", "sqlserver", "dbo"},
	} {
		t.Run(tc.driver, func(t *testing.T) {
			dsn := os.Getenv("LOOKUP_TEST_" + strings.ToUpper(tc.driver))
			if tc.driver == "sqlite" {
				dsn = filepath.Join(t.TempDir(), "db file.db")
			}
			if dsn == "" {
				t.Skip("no temporary database")
			}
			db, err := sql.Open(tc.db, dsn)
			require.NoError(t, err)
			defer db.Close()
			spec := example()
			spec.Driver = tc.driver
			spec.Schema = tc.schema
			spec.Table = "test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
			table := spec.Table
			if tc.schema != "" {
				table = tc.schema + "." + table
			}
			_, err = db.Exec("CREATE TABLE " + table + " (telegram_id BIGINT, shop VARCHAR(40), reference VARCHAR(40), status VARCHAR(60), amount INT, passport VARCHAR(30))")
			require.NoError(t, err)
			defer db.Exec("DROP TABLE " + table)
			_, err = db.Exec("INSERT INTO " + table + " VALUES (81,'north','A-1','READY',300,'NEVER'),(82,'north','A-1','OTHER',400,'SECRET'),(81,'south','A-1','OTHER SHOP',100,'SECRET'),(81,'north','D','one',1,NULL),(81,'north','D','two',2,NULL)")
			require.NoError(t, err)
			tool, err := compile(spec, dsn)
			require.NoError(t, err)
			require.NotContains(t, tool.statement(), "passport")
			ctx := context.Background()
			out, err := tool.Read(ctx, 81, "A-1")
			require.NoError(t, err)
			require.Equal(t, "Мой заказ\nСтатус: READY\nСумма: 300", out)
			for _, arg := range []string{"D", "a-1", "unknown", "A-1' OR '1'='1"} {
				out, err = tool.Read(ctx, 81, arg)
				require.ErrorIs(t, err, ErrMissing)
				require.Empty(t, out)
			}
			for _, id := range []int64{0, -1, 83} {
				_, err = tool.Read(ctx, id, "A-1")
				require.ErrorIs(t, err, ErrMissing)
			}
			missing := spec
			missing.Fields = []string{"balance"}
			absent, err := compile(missing, dsn)
			require.NoError(t, err)
			out, err = absent.Read(ctx, 81, "A-1")
			require.ErrorIs(t, err, ErrUnavailable)
			require.Empty(t, out)
			spec.Reference = ""
			tool, err = compile(spec, dsn)
			require.NoError(t, err)
			out, err = tool.Read(ctx, 82, "")
			require.NoError(t, err)
			require.Contains(t, out, "OTHER")
			_, err = tool.Read(ctx, 81, "")
			require.ErrorIs(t, err, ErrMissing)
			canceled, cancel := context.WithCancel(ctx)
			cancel()
			_, err = tool.Read(canceled, 81, "")
			require.ErrorIs(t, err, ErrUnavailable)
		})
	}
}

func TestOneC(t *testing.T) {
	s := example()
	s.Driver = "1c"
	s.Schema = ""
	s.Table = "Document_ЗаказКлиента"
	s.Fields = []string{"Статус", "Сумма"}
	response := `{"value":[{"telegram_id":"81","shop":"north","reference":"A-1","Статус":"Готов","Сумма":40,"Паспорт":"SECRET"}]}`
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, ok := r.BasicAuth()
		q := r.URL.Query()
		if !ok || u != "reader" || p != "pass" || r.Method != "GET" || r.URL.Path != "/shop/odata/standard.odata/Document_ЗаказКлиента" ||
			q.Get("$select") != "telegram_id,shop,reference,Статус,Сумма" || q.Get("$format") != "json" || q.Get("$top") != "2" || q.Get("$filter") != "telegram_id eq '81' and shop eq 'north' and reference eq 'A-1'" {
			t.Error("unexpected OData request")
		}
		fmt.Fprint(w, response)
	}))
	defer server.Close()
	secret := fmt.Sprintf(`{"url":"%s/shop/odata/standard.odata","user":"reader","password":"pass"}`, server.URL)
	_, err := compile(s, strings.Replace(secret, "https:", "http:", 1))
	require.Error(t, err)
	tool, err := compile(s, secret)
	require.NoError(t, err)
	keys := []string{"81", "north", "A-1"}
	fetch := func() (string, error) {
		row, err := tool.odata(context.Background(), keys, server.Client().Transport)
		if err != nil {
			return "", err
		}
		return tool.format(keys, row)
	}
	out, err := fetch()
	require.NoError(t, err)
	require.Equal(t, "Мой заказ\nСтатус: Готов\nСумма: 40", out)
	original := response
	for _, response = range []string{strings.Replace(original, "81", "82", 1), strings.Replace(original, "north", "other", 1), strings.Replace(original, "A-1", "A-2", 1), `{"value":[]}`, `{"value":[{},{}]}`, strings.Repeat("x", 32769), original + "{}"} {
		out, err = fetch()
		require.Error(t, err)
		require.Empty(t, out)
	}
}
