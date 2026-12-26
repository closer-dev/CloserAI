package support

import (
	"math"
	"strconv"
	"time"

	"closerai/internal/kernel"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func days(c *gin.Context) int {
	n, err := strconv.Atoi(c.Query("days"))
	if err != nil || n < 1 || n > 366 {
		return 30
	}
	return n
}

// Reporting uses a half-open local calendar interval and a fixed observation
// instant. Later repeats are counted even if they fall outside the cohort.
func period(c *gin.Context) (time.Time, time.Time, time.Time, error) {
	zone, err := time.LoadLocation(c.DefaultQuery("zone", "Europe/Moscow"))
	if err != nil {
		return time.Time{}, time.Time{}, time.Time{}, err
	}
	now := time.Now().In(zone)
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, zone)
	end := start.AddDate(0, 0, 1)
	if raw := c.Query("end"); raw != "" {
		d, e := time.ParseInLocation("2006-01-02", raw, zone)
		if e != nil {
			return start, end, now, e
		}
		end = d.AddDate(0, 0, 1)
	}
	if c.Query("previous") == "1" {
		end = end.AddDate(0, 0, -days(c))
	}
	return end.AddDate(0, 0, -days(c)), end, now, nil
}

const cohortSQL = `WITH selected AS (
 SELECT e.*,coalesce(e.confirmed,e.answered,e.opened) AS anchor,c.customer_id
 FROM support_episodes e JOIN messages m ON m.id=e.question_id JOIN conversations c ON c.id=m.conversation_id
 WHERE e.bot_id=$1 AND e.opened>=$2 AND e.opened<$3 AND e.opened<=$4
), timeline AS (
 SELECT id,customer_id,topic,anchor AS at_time,false AS is_question FROM selected WHERE topic IS NOT NULL
 UNION ALL
 SELECT x.id,xc.customer_id,x.topic,x.opened,true
 FROM support_episodes x JOIN messages xm ON xm.id=x.question_id JOIN conversations xc ON xc.id=xm.conversation_id
 WHERE x.bot_id=$1 AND x.topic IS NOT NULL AND x.opened>=$2
 AND x.opened<=least($4,(SELECT max(anchor) FROM selected)+interval '48 hours')
), repeats AS (
 SELECT id,is_question,bool_or(is_question) OVER (PARTITION BY customer_id,topic ORDER BY at_time
 RANGE BETWEEN interval '1 microsecond' FOLLOWING AND interval '48 hours' FOLLOWING) AS repeated
 FROM timeline
), cohort AS (
 SELECT s.*,s.anchor+interval '48 hours'<=$4 AS mature,coalesce(r.repeated,false) AS repeated
 FROM selected s LEFT JOIN repeats r ON r.id=s.id AND NOT r.is_question
)
SELECT count(*) AS total,count(*) FILTER(WHERE mature) AS mature,
 count(*) FILTER(WHERE reason IN ('generation_failed','search_failed')) AS technical,
 count(*) FILTER(WHERE reason='operator_requested') AS explicit_staff,
 count(*) FILTER(WHERE mature AND topic IS NOT NULL AND confirmed IS NOT NULL AND NOT repeated AND NOT unresolved AND queued IS NULL AND taken IS NULL) AS solved,
 count(*) FILTER(WHERE NOT mature) AS observing,count(*) FILTER(WHERE confirmed IS NULL) AS unconfirmed,
 count(*) FILTER(WHERE repeated) AS repeated,count(*) FILTER(WHERE queued IS NOT NULL) AS handed,
 round(100.0*count(*) FILTER(WHERE mature AND topic IS NOT NULL AND confirmed IS NOT NULL AND NOT repeated AND NOT unresolved AND queued IS NULL AND taken IS NULL)/nullif(count(*) FILTER(WHERE mature),0),1)::text AS percent,count(*) FILTER(WHERE topic IS NULL) AS unknown,count(*) FILTER(WHERE unresolved AND taken IS NULL) AS unresolved,
 percentile_cont(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM answered-opened)) FILTER(WHERE NOT unresolved AND NOT series AND answered>=opened) AS single_p50,
 percentile_cont(0.95) WITHIN GROUP (ORDER BY extract(epoch FROM answered-opened)) FILTER(WHERE NOT unresolved AND NOT series AND answered>=opened) AS single_p95,
 percentile_cont(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM answered-opened)) FILTER(WHERE NOT unresolved AND series AND answered>=opened) AS series_p50,
 percentile_cont(0.95) WITHIN GROUP (ORDER BY extract(epoch FROM answered-opened)) FILTER(WHERE NOT unresolved AND series AND answered>=opened) AS series_p95,
 percentile_cont(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM taken-queued)) FILTER(WHERE taken>=queued) AS wait_p50,
 percentile_cont(0.95) WITHIN GROUP (ORDER BY extract(epoch FROM taken-queued)) FILTER(WHERE taken>=queued) AS wait_p95
 FROM cohort`

const spendSQL = `WITH calls AS (
 SELECT * FROM model_attempts WHERE tenant_id=$1 AND bot_id=$2 AND started>=$3 AND started<$4
)
SELECT coalesce(purpose,'total') AS purpose,model,count(*) AS attempts,
 count(*) FILTER(WHERE input_tokens IS NULL AND total_tokens IS NULL) AS unknown,
 count(*) FILTER(WHERE cost IS NULL) AS incomplete,sum(input_tokens)::text AS input,sum(output_tokens)::text AS output,
 round(sum(cost),8)::text AS cost,CASE WHEN count(*)=count(cost) THEN round(sum(cost)/nullif($5::bigint,0),6)::text END AS per_solution,round(sum(estimate),8)::text AS estimate,
 round(sum(estimate-cost),8)::text AS markup,
 string_agg(DISTINCT ((rate->>'markup_bps')::numeric*0.01)::text,', ') AS markup_percent
 FROM calls GROUP BY GROUPING SETS ((),(purpose,model)) ORDER BY grouping(purpose) DESC,purpose,model`

func netHours(solved, handed int64, minutes, extra, review float64) float64 {
	return (float64(solved)*minutes-float64(handed)*extra)/60 - review
}
func (s *Service) reportRoutes(g *gin.RouterGroup, identity func(*gin.Context) kernel.Identity, owner gin.HandlerFunc) {
	g.POST("/classify", func(c *gin.Context) {
		var v struct {
			Message int64  `json:"message" binding:"required"`
			Topic   string `json:"topic" binding:"max=80"`
		}
		if !body(c, &v) {
			return
		}
		var id uuid.UUID
		err := s.pool.QueryRow(c.Request.Context(), `UPDATE support_episodes SET topic=nullif(closer_lower(btrim($1)),'') WHERE answer_id=$2 AND bot_id=$3 RETURNING id`, mask(v.Topic, nil), v.Message, botID(c)).Scan(&id)
		reply(c, gin.H{"id": id}, err)
	})
	g.GET("/report", owner, func(c *gin.Context) {
		from, to, now, err := period(c)
		if err != nil {
			invalid(c, "проверьте дату и часовой пояс")
			return
		}
		ctx := c.Request.Context()
		query := func(sql string, args ...any) []map[string]any {
			if err != nil {
				return nil
			}
			rows, e := s.pool.Query(ctx, sql, args...)
			if e != nil {
				err = e
				return nil
			}
			var data []map[string]any
			data, err = pgx.CollectRows(rows, pgx.RowToMap)
			return data
		}
		bot := botID(c)
		cohort := query(cohortSQL, bot, from, to, now)
		if err != nil {
			reply(c, nil, err)
			return
		}
		stats := cohort[0]
		if c.Query("minutes") != "" && c.Query("extra") != "" && c.Query("review") != "" {
			var values []float64
			for _, key := range []string{"minutes", "extra", "review"} {
				v, e := strconv.ParseFloat(c.Query(key), 64)
				if e != nil || math.IsNaN(v) || v < 0 || v > 100000 {
					invalid(c, "проверьте значения времени")
					return
				}
				values = append(values, v)
			}
			stats["hours"] = netHours(stats["solved"].(int64), stats["handed"].(int64), values[0], values[1], values[2])
		}
		tenant := identity(c).TenantID
		spend := query(spendSQL, tenant, bot, from, to, stats["solved"])
		history := query(`SELECT id::text,purpose,model,state,started,input_tokens,output_tokens,total_tokens,excluded,cost::text,estimate::text FROM model_attempts WHERE tenant_id=$1 AND bot_id=$2 AND started>=$3 AND started<$4 ORDER BY started DESC LIMIT 100`, tenant, bot, from, to)
		topics := query(`WITH top AS (
 SELECT topic,count(*) AS n FROM support_episodes WHERE bot_id=$1 AND opened>=$2 AND opened<$3 AND queued IS NOT NULL
 GROUP BY topic ORDER BY n DESC,topic LIMIT 5)
 SELECT t.topic,t.n,ARRAY(SELECT g.example FROM support_gaps g JOIN support_episodes e ON e.question_id=g.message_id AND e.bot_id=g.bot_id
 WHERE e.bot_id=$1 AND e.opened>=$2 AND e.opened<$3 AND e.queued IS NOT NULL AND e.topic IS NOT DISTINCT FROM t.topic AND NOT g.excluded
 ORDER BY e.opened DESC LIMIT 3) AS examples FROM top t ORDER BY n DESC,t.topic`, bot, from, to)
		reply(c, gin.H{"from": from, "to": to, "as_of": now, "stats": stats, "spend": spend, "history": history, "topics": topics}, err)
	})
}
