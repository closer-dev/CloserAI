package db_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"

	"closerai/db/migrations"
	"closerai/internal/platform/db"
)

func upgradeDB(t *testing.T) (context.Context, *pgxpool.Pool) {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	admin, err := db.Connect(ctx, raw)
	require.NoError(t, err)
	t.Cleanup(admin.Close)
	schema := "upgrade_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = admin.Exec(ctx, "CREATE SCHEMA "+schema)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := admin.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		require.NoError(t, err)
	})
	u, err := url.Parse(raw)
	require.NoError(t, err)
	q := u.Query()
	q.Set("search_path", schema+",public")
	u.RawQuery = q.Encode()
	pool, err := db.Connect(ctx, u.String())
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	// public is needed for vector. Never let Goose pick up the current
	// version table there and skip creating the legacy schema.
	previous := goose.TableName()
	goose.SetTableName(schema + "_version")
	t.Cleanup(func() { goose.SetTableName(previous) })
	var actual string
	require.NoError(t, pool.QueryRow(ctx, "SELECT current_schema()").Scan(&actual))
	require.Equal(t, schema, actual)
	return ctx, pool
}

func TestUpgradeFromSupport16(t *testing.T) {
	ctx, pool := upgradeDB(t)
	raw := stdlib.OpenDBFromPool(pool)
	defer raw.Close()
	goose.SetBaseFS(migrations.FS)
	require.NoError(t, goose.SetDialect("postgres"))
	require.NoError(t, goose.UpToContext(ctx, raw, ".", 16))
	version, err := goose.GetDBVersionContext(ctx, raw)
	require.NoError(t, err)
	require.EqualValues(t, 16, version)
	a, b, base, draft := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	run := func(sql string, args ...any) { _, err := pool.Exec(ctx, sql, args...); require.NoError(t, err) }
	run("INSERT INTO tenants(id,name) VALUES($1,'upgrade')", a)
	run("INSERT INTO bots(id,tenant_id,tg_bot_id,username,token_enc,webhook_secret) VALUES($1,$2,110,'test','test','test')", b, a)
	run(`INSERT INTO documents(id,tenant_id,title,source_type,status,revision_state,embed_model) VALUES
 ($1,$3,'old','file','ready','active','test'),($2,$3,'new','file','ready','draft','test')`, base, draft, a)
	run("INSERT INTO support_policy_drafts(id,base_id,bot_id) VALUES($1,$2,$3)", draft, base, b)
	run(`INSERT INTO support_policy_checks(draft_id,question,state,before_answer,after_answer) VALUES($1,'price','done','{"text":"A"}','{"text":"B"}')`, draft)
	for range 2 {
		require.NoError(t, db.Migrate(ctx, pool))
	}
	var kept, shared bool
	require.NoError(t, pool.QueryRow(ctx, `SELECT before_answer->>'text'='A' AND after_answer->>'text'='B' AND snapshot IS NULL
 AND reviewed_at IS NULL AND NOT EXISTS(SELECT FROM model_attempts),team_document_visible($2,$3,$4)
 FROM support_policy_checks WHERE draft_id=$1`, draft, a, b, base).Scan(&kept, &shared))
	require.True(t, kept)
	require.True(t, shared)
}

func TestUpgradeFromReleasedVersion8(t *testing.T) {
	ctx, pool := upgradeDB(t)
	// Freeze the released numbering: version 8 already created pending_replies.
	legacy := fstest.MapFS{}
	entries, err := migrations.FS.ReadDir(".")
	require.NoError(t, err)
	for _, entry := range entries {
		var version int
		if n, _ := fmt.Sscanf(entry.Name(), "%d_", &version); n != 1 || version > 7 {
			continue
		}
		data, err := migrations.FS.ReadFile(entry.Name())
		require.NoError(t, err)
		legacy[entry.Name()] = &fstest.MapFile{Data: data}
	}
	legacy["00008_pending_replies.sql"] = &fstest.MapFile{Data: []byte(`-- +goose Up
CREATE TABLE pending_replies (
    quoted_answer text NOT NULL DEFAULT '',
    message_id bigint PRIMARY KEY REFERENCES messages(id) ON DELETE CASCADE,
    conversation_id uuid NOT NULL REFERENCES conversations(id) ON DELETE CASCADE
);
CREATE INDEX pending_replies_conversation ON pending_replies(conversation_id, message_id);
-- +goose Down
DROP TABLE pending_replies;
`)}
	sqlDB := stdlib.OpenDBFromPool(pool)
	defer sqlDB.Close()
	goose.SetBaseFS(legacy)
	require.NoError(t, goose.SetDialect("postgres"))
	require.NoError(t, goose.UpContext(ctx, sqlDB, "."))
	tenantID, userID := uuid.New(), uuid.New()
	_, err = pool.Exec(ctx, "INSERT INTO tenants (id,name) VALUES ($1,'upgrade test')", tenantID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, "INSERT INTO users (id,tenant_id,email,password_hash,role) VALUES ($1,$2,$3,'preserved-hash','owner')", userID, tenantID, uuid.NewString()+"@example.com")
	require.NoError(t, err)

	require.NoError(t, db.Migrate(ctx, pool))
	require.NoError(t, db.Migrate(ctx, pool), "upgrade must be idempotent")
	var active bool
	var version int64
	var hash string
	require.NoError(t, pool.QueryRow(ctx, "SELECT is_active,auth_version,password_hash FROM users WHERE id=$1", userID).Scan(&active, &version, &hash))
	require.True(t, active)
	require.Zero(t, version)
	require.Equal(t, "preserved-hash", hash)
	var table string
	require.NoError(t, pool.QueryRow(ctx, "SELECT 'pending_replies'::regclass::text").Scan(&table))
}
