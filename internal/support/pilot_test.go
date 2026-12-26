package support

import (
	"context"
	"os"
	"testing"
	"time"

	"closerai/internal/kernel"
	"closerai/internal/platform/db"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
)

func TestEvaluatePolicy(t *testing.T) {
	for _, v := range []struct{ expected, text, verdict string }{
		{"бесплатна", "Доставка не бесплатна.", "error"},
		{"бесплатна", "Курьерская доставка стоит 349 ₽.", "error"},
		{"бесплатна", "Доставка бесплатна.", "pass"},
		{"5 рабочих дней", "15 рабочих дней", "error"},
		{"5 рабочих дней", "пять рабочих дней", "manual"},
		{"от 5000 ₽", "свыше 5 000 рублей", "error"},
		{"", "Без эталона", "manual"},
	} {
		c := checkResult{State: "done", Expected: v.expected, Before: &PolicyAnswer{Text: "до"}, After: &PolicyAnswer{Text: v.text}}
		require.Equal(t, v.verdict, evaluate(c), v.text)
	}
	require.Equal(t, "manual", evaluate(checkResult{State: "done", Question: "Курьерская доставка?", Expected: "бесплатна", Before: &PolicyAnswer{Text: "до"}, After: &PolicyAnswer{Text: "Курьер платный. Самовывоз бесплатно."}}))
	require.False(t, kernel.ConditionMatch("не бесплатна", "бесплатна"))
	require.True(t, kernel.ConditionMatch("от 5 000 рублей", "от 5000 ₽"))
	require.Len(t, defaultChecks("ул. Зимняя, 500. Телефон 1234567. Доставка 349 ₽, бесплатная от 6 000 ₽"), 4)
	require.Len(t, defaultChecks("Заказ № 500, доставка 349 ₽"), 1)
	require.Equal(t, "[…] […] […] […] 5999 ₽", mask("Иван ABC-456 a@mail.org https://example.org/b 5999 ₽", []string{"Иван"}))
}

func TestNetHours(t *testing.T) {
	require.Equal(t, 79.5, netHours(1620, 1980, 4, .5, 12))
	require.Equal(t, -1.5, netHours(0, 60, 4, .5, 1))
	require.Zero(t, netHours(0, 0, 0, 0, 0))
}

// Execute the production cohort query on synthetic rows with a frozen clock.
func TestObservation(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, url)
	require.NoError(t, err)
	defer pool.Close()
	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `CREATE TEMP TABLE support_episodes(id int,question_id int,bot_id uuid,topic text,opened timestamptz,answered timestamptz,confirmed timestamptz,queued timestamptz,taken timestamptz,unresolved bool,series bool,reason text);
 CREATE TEMP TABLE messages(id int,conversation_id int);CREATE TEMP TABLE conversations(id int,customer_id int);
 INSERT INTO messages VALUES(1,1),(2,2);INSERT INTO conversations VALUES(1,1),(2,1);`)
	require.NoError(t, err)
	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	bot := uuid.New()
	read := func(at time.Time) map[string]any {
		rows, e := tx.Query(ctx, cohortSQL, bot, now.Add(-time.Hour), now.Add(time.Hour), at)
		require.NoError(t, e)
		res, e := pgx.CollectOneRow(rows, pgx.RowToMap)
		require.NoError(t, e)
		return res
	}
	require.EqualValues(t, 0, read(now)["total"])
	_, err = tx.Exec(ctx, "INSERT INTO support_episodes VALUES(1,1,$1,'A',$2,$2,$2,NULL,NULL,false,false)", bot, now)
	require.NoError(t, err)
	require.EqualValues(t, 1, read(now)["observing"])
	for _, v := range []struct {
		minutes int
		topic   string
		solved  int
	}{{2879, "A", 0}, {2880, "A", 0}, {2881, "A", 1}, {2879, "B", 1}} {
		_, err = tx.Exec(ctx, "INSERT INTO support_episodes VALUES(2,2,$1,$2,$3,NULL,NULL,NULL,NULL,true,false)", bot, v.topic, now.Add(time.Duration(v.minutes)*time.Minute))
		require.NoError(t, err)
		require.EqualValues(t, v.solved, read(now.Add(72 * time.Hour))["solved"])
		_, err = tx.Exec(ctx, "DELETE FROM support_episodes WHERE id=2")
		require.NoError(t, err)
	}
	_, err = tx.Exec(ctx, "UPDATE support_episodes SET confirmed=NULL")
	require.NoError(t, err)
	require.EqualValues(t, 0, read(now.Add(48 * time.Hour))["solved"])
	_, err = tx.Exec(ctx, "UPDATE support_episodes SET reason='generation_failed',queued=answered,unresolved=true")
	require.NoError(t, err)
	stats := read(now.Add(72 * time.Hour))
	require.EqualValues(t, stats["total"], stats["handed"])
	require.EqualValues(t, 1, stats["technical"])
	require.EqualValues(t, 0, stats["explicit_staff"])
	_, err = tx.Exec(ctx, "UPDATE support_episodes SET reason='operator_requested'")
	require.NoError(t, err)
	require.EqualValues(t, 1, read(now)["explicit_staff"])
	require.Nil(t, stats["single_p95"])
	require.Equal(t, "0.0", stats["percent"])
	require.Nil(t, read(now)["percent"])
	if os.Getenv("PILOT_PLAN") != "1" {
		return
	}
	_, err = tx.Exec(ctx, `INSERT INTO messages SELECT i,i FROM generate_series(3,5002) i;
 INSERT INTO conversations SELECT i,i FROM generate_series(3,5002) i;
 CREATE UNIQUE INDEX ON messages(id);CREATE UNIQUE INDEX ON conversations(id);
 CREATE INDEX ON support_episodes(bot_id,opened)`)
	require.NoError(t, err)
	_, err = tx.Exec(ctx, `INSERT INTO support_episodes SELECT i,i,$1,'A',ts,ts,ts,NULL,NULL,false,false
 FROM generate_series(3,5002) i CROSS JOIN LATERAL (SELECT $2::timestamptz + interval '0.5s'*i AS ts) d`, bot, now)
	require.NoError(t, err)
	_, err = tx.Exec(ctx, `ANALYZE messages;ANALYZE conversations;ANALYZE support_episodes;SET LOCAL statement_timeout = '25s'`)
	require.NoError(t, err)
	rows, err := tx.Query(ctx, "EXPLAIN (ANALYZE,BUFFERS) "+cohortSQL, bot, now.Add(-time.Hour), now.Add(time.Hour), now.Add(72*time.Hour))
	require.NoError(t, err)
	plan, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)
	for _, line := range plan {
		t.Log(line)
	}
}
