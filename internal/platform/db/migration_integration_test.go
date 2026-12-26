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

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"

	"closerai/db/migrations"
	"closerai/internal/auth/app"
	"closerai/internal/auth/domain"
	"closerai/internal/auth/infra/postgres"
	"closerai/internal/auth/infra/security"
	"closerai/internal/platform/db"
)

func TestUpgradeFromReleasedVersion8(t *testing.T) {
	testUpgrade(t, 8)
}

func TestUpgradeFromServerVersion3(t *testing.T) {
	testUpgrade(t, 3)
}

func TestUpgradeFromProductionVersion16(t *testing.T) {
	testUpgrade(t, 16)
}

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

func TestUpgradeFromPilot27(t *testing.T) { testUpgrade(t, 27) }

func TestUpgradeFromPilot26(t *testing.T) { testUpgrade(t, 26) }

func TestUpgradeFromPilot25(t *testing.T) {
	testUpgrade(t, 25)
}

func TestUpgradeFromCampus20(t *testing.T) {
	testUpgrade(t, 20)
}

func testUpgrade(t *testing.T, fromVersion int) {
	ctx, pool := upgradeDB(t)
	var schema string
	require.NoError(t, pool.QueryRow(ctx, "SELECT current_schema()").Scan(&schema))
	// Freeze the released numbering: version 8 already created pending_replies.
	legacy := fstest.MapFS{}
	entries, err := migrations.FS.ReadDir(".")
	require.NoError(t, err)
	for _, entry := range entries {
		var version int
		limit := fromVersion
		if fromVersion == 8 {
			limit = 7
		}
		if n, _ := fmt.Sscanf(entry.Name(), "%d_", &version); n != 1 || version > limit {
			continue
		}
		data, err := migrations.FS.ReadFile(entry.Name())
		require.NoError(t, err)
		legacy[entry.Name()] = &fstest.MapFile{Data: data}
	}
	if fromVersion == 8 {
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
	}
	sqlDB := stdlib.OpenDBFromPool(pool)
	defer sqlDB.Close()
	// An unqualified version table can resolve to public.goose_db_version via
	// search_path and silently skip every legacy migration on an upgraded DB.
	previousTable := goose.TableName()
	goose.SetTableName(schema + ".goose_db_version")
	defer goose.SetTableName(previousTable)
	goose.SetBaseFS(legacy)
	defer goose.SetBaseFS(migrations.FS)
	require.NoError(t, goose.SetDialect("postgres"))
	require.NoError(t, goose.UpContext(ctx, sqlDB, "."))
	legacyVersion, err := goose.GetDBVersionContext(ctx, sqlDB)
	require.NoError(t, err)
	require.EqualValues(t, fromVersion, legacyVersion)
	var accessColumns int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns
		WHERE table_schema=$1 AND table_name='users' AND column_name IN ('is_active','auth_version')`, schema).Scan(&accessColumns))
	if fromVersion < 9 {
		require.Zero(t, accessColumns, "legacy fixture must not already have access columns")
	} else {
		require.Equal(t, 2, accessColumns)
	}
	tenantID, userID := uuid.New(), uuid.New()
	_, err = pool.Exec(ctx, "INSERT INTO tenants (id,name) VALUES ($1,'upgrade test')", tenantID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, "INSERT INTO users (id,tenant_id,email,password_hash,role) VALUES ($1,$2,$3,'preserved-hash','owner')", userID, tenantID, uuid.NewString()+"@example.com")
	require.NoError(t, err)

	// Verify the access migration itself before later migrations are applied.
	goose.SetBaseFS(migrations.FS)
	if fromVersion < 9 {
		require.NoError(t, goose.UpToContext(ctx, sqlDB, ".", 9))
	}
	gotVersion, err := goose.GetDBVersionContext(ctx, sqlDB)
	require.NoError(t, err)
	require.EqualValues(t, max(9, fromVersion), gotVersion)
	repo := postgres.NewUserRepository(pool)
	uBefore, err := repo.ByID(ctx, tenantID, userID)
	require.NoError(t, err)
	require.True(t, uBefore.IsActive)
	require.Zero(t, uBefore.AuthVersion)
	require.Equal(t, "preserved-hash", uBefore.PasswordHash)
	// A real pre-release JWT omits av. It works as version 0 after upgrading,
	// then stops working permanently once the user's sessions are revoked.
	legacyToken, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub": userID.String(), "tid": tenantID.String(), "role": "owner",
		"exp": time.Now().Add(time.Hour).Unix(),
	}).SignedString([]byte("upgrade-test-secret"))
	require.NoError(t, err)
	svc := &app.Service{Deps: app.Deps{Users: repo, Tokens: security.NewJWT("upgrade-test-secret")}}
	id, err := svc.Authenticate(ctx, legacyToken)
	require.NoError(t, err)
	require.Zero(t, id.AuthVersion)
	require.NoError(t, svc.LogoutAll(ctx, id))
	_, err = svc.Authenticate(ctx, legacyToken)
	require.ErrorIs(t, err, domain.ErrInvalidSession)

	require.NoError(t, db.Migrate(ctx, pool))
	require.NoError(t, db.Migrate(ctx, pool), "upgrade must be idempotent")
	var active bool
	var version int64
	var hash string
	require.NoError(t, pool.QueryRow(ctx, "SELECT is_active,auth_version,password_hash FROM users WHERE id=$1", userID).Scan(&active, &version, &hash))
	require.True(t, active)
	require.EqualValues(t, 1, version, "later migrations preserve the session revocation")
	require.Equal(t, "preserved-hash", hash)
	gotVersion, err = goose.GetDBVersionContext(ctx, sqlDB)
	require.NoError(t, err)
	require.EqualValues(t, 28, gotVersion)
	var folded string
	var matches bool
	require.NoError(t, pool.QueryRow(ctx, `SELECT closer_lower('Ёж ЯНВАРЬ TEST'),
 closer_terms('Доставка',to_tsvector('russian','Доставка')) @@ websearch_to_tsquery('russian',closer_lower('ДОСТАВКИ'))`).Scan(&folded, &matches))
	require.Equal(t, "ёж январь test", folded)
	require.True(t, matches)
	for _, name := range []string{"password_resets", "resource_limits", "generation_budgets", "reply_delivery_attempts", "verdict_processing", "support_episodes", "bot_knowledge", "support_data_tools"} {
		var present bool
		require.NoError(t, pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", schema+"."+name).Scan(&present))
		require.True(t, present, name)
	}
	var table string
	require.NoError(t, pool.QueryRow(ctx, "SELECT 'pending_replies'::regclass::text").Scan(&table))
}
