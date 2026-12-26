package knowledge

import (
	"context"
	"os"
	"testing"

	"closerai/internal/kernel"
	"closerai/internal/platform/db"
	"github.com/google/uuid"
	"github.com/pgvector/pgvector-go"
	"github.com/stretchr/testify/require"
)

func TestScopeMatrix(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, url)
	require.NoError(t, err)
	defer pool.Close()
	require.NoError(t, db.Migrate(ctx, pool))
	s := &Service{pool: pool, modelName: "matrix"}
	v := make([]float32, 1024)
	v[0] = 1
	exec := func(sql string, args ...any) { _, err := pool.Exec(ctx, sql, args...); require.NoError(t, err) }
	company := func() (uuid.UUID, uuid.UUID, uuid.UUID) {
		tenant, a, b := uuid.New(), uuid.New(), uuid.New()
		exec("INSERT INTO tenants(id,name) VALUES($1,'matrix')", tenant)
		for _, bot := range []uuid.UUID{a, b} {
			exec(`INSERT INTO bots(id,tenant_id,tg_bot_id,username,token_enc,webhook_secret) VALUES($1,$2,hashtextextended($1::uuid::text,0),'test','test','test')`, bot, tenant)
		}
		return tenant, a, b
	}
	doc := func(tenant uuid.UUID, title, state string, pub bool, bot, user any) uuid.UUID {
		id := uuid.New()
		exec(`INSERT INTO documents(id,tenant_id,title,source_type,status,revision_state,embed_model,published,telegram_bot_id,telegram_user_id,telegram_message_id)
 VALUES($1,$2,$3,'file','ready',$4,'matrix',$5,$6,$7,$7)`, id, tenant, title, state, pub, bot, user)
		exec("INSERT INTO chunks(tenant_id,document_id,chunk_index,content,embedding) VALUES($1,$2,0,$3,$4)", tenant, id, title, pgvector.NewVector(v))
		return id
	}
	check := func(tenant uuid.UUID, scope kernel.KnowledgeScope, want ...string) {
		hits, err := s.Search(ctx, tenant, scope, "доставка", v)
		require.NoError(t, err)
		var got []string
		for _, h := range hits {
			got = append(got, h.Title)
		}
		require.ElementsMatch(t, want, got)
	}
	a, b, c := company()
	defer exec("DELETE FROM tenants WHERE id=$1", a)
	x, y, z := company()
	defer exec("DELETE FROM tenants WHERE id=$1", x)
	doc(x, "доставка 999", "active", true, nil, nil)
	active := doc(a, "Доставка 349", "active", true, nil, nil)
	doc(a, "приватная справка", "active", false, nil, nil)
	doc(a, "архив", "retired", false, nil, nil)
	next := doc(a, "доставка 600", "draft", false, nil, nil)
	exec("INSERT INTO support_policy_drafts VALUES($1,$2,$3)", next, active, b)
	doc(a, "личный 1", "active", false, b, 1)
	doc(a, "личный 2", "active", false, b, 2)
	check(a, kernel.KnowledgeScope{Audience: b}, "Доставка 349", "приватная справка")
	check(a, kernel.KnowledgeScope{Audience: b, PublishedOnly: true}, "Доставка 349")
	check(a, kernel.KnowledgeScope{Audience: y})
	check(x, kernel.KnowledgeScope{Audience: y}, "доставка 999")
	check(x, kernel.KnowledgeScope{Audience: z}, "доставка 999")
	for _, q := range []string{"доставка", "ДОСТАВКА", "ДосТавка", "доставки"} {
		t.Run(q, func(t *testing.T) {
			rows, err := s.PublishedSnippets(ctx, a, b, q)
			require.NoError(t, err)
			require.Len(t, rows, 1)
			require.Equal(t, "Доставка 349", rows[0].Excerpt)
			hits, err := s.Search(ctx, a, kernel.KnowledgeScope{Audience: b}, q, v)
			require.NoError(t, err)
			require.Len(t, hits, 2)
			require.Equal(t, active, hits[0].DocumentID)
			// Both the vector and lexical lists must contribute to RRF.
			require.Greater(t, hits[0].Score, 1.0/61)
		})
	}
	exec("INSERT INTO bot_knowledge(tenant_id,bot_id) VALUES($1,$2)", a, b)
	check(a, kernel.KnowledgeScope{Audience: b})
	check(a, kernel.KnowledgeScope{Audience: b, PreviewDocument: next})
	check(a, kernel.KnowledgeScope{Audience: b, PublishedOnly: true})
	snippets, err := s.PublishedSnippets(ctx, a, b, "доставка")
	require.NoError(t, err)
	require.Empty(t, snippets)
	check(a, kernel.KnowledgeScope{Audience: c}, "Доставка 349", "приватная справка")
	check(a, kernel.KnowledgeScope{BotID: b, TelegramUser: 1}, "личный 1")
	check(a, kernel.KnowledgeScope{BotID: b, TelegramUser: 2}, "личный 2")
	check(a, kernel.KnowledgeScope{BotID: c, TelegramUser: 1})
	exec("UPDATE bot_knowledge SET documents=ARRAY[$1::uuid] WHERE bot_id=$2", active, b)
	check(a, kernel.KnowledgeScope{Audience: b, PreviewDocument: next}, "доставка 600")
	check(a, kernel.KnowledgeScope{Audience: b}, "Доставка 349")
	check(a, kernel.KnowledgeScope{Audience: c, PreviewDocument: next}, "приватная справка")
	_, err = s.Search(ctx, a, kernel.KnowledgeScope{BotID: b}, "q", v)
	require.Error(t, err)
	_, err = s.Search(ctx, a, kernel.KnowledgeScope{PublishedOnly: true, PreviewDocument: next}, "q", v)
	require.Error(t, err)
}
