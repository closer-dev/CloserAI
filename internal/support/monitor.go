package support

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type Probe func(context.Context) error

// Targets are administrator settings only. Never follow redirects with credentials.
func HTTPProbe(base, key, model string) Probe {
	return func(ctx context.Context) error {
		u, err := url.Parse(strings.TrimSpace(base))
		if err != nil || u.Host == "" || u.User != nil || model != "" && u.Scheme != "https" {
			return errors.New("invalid target")
		}
		method := "HEAD"
		if model != "" {
			u = u.JoinPath("models")
			method = "GET"
		} else {
			u.Path = "/"
			u.RawPath = ""
		}
		req, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
		if err != nil {
			return err
		}
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		client := http.Client{Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		res, err := client.Do(req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			return fmt.Errorf("HTTP %d", res.StatusCode)
		}
		if model == "" {
			return nil
		}
		var list struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&list); err != nil {
			return err
		}
		for _, v := range list.Data {
			if v.ID == model {
				return nil
			}
		}
		return errors.New("model unavailable")
	}
}
func (s *Service) signal(ctx context.Context, b uuid.UUID, kind, body string) error {
	q := s.q(ctx)
	var id int64
	if err := q.QueryRow(ctx, "INSERT INTO support_signals(bot_id,kind,body) VALUES($1,$2,$3) RETURNING id", b, kind, body).Scan(&id); err != nil {
		return err
	}
	rows, err := q.Query(ctx, `SELECT st.chat_id FROM support_staff st JOIN users u ON u.id=st.user_id JOIN support_automation a ON a.bot_id=st.bot_id WHERE st.bot_id=$1 AND a.alerts AND u.is_active AND u.role='owner'`, b)
	if err != nil {
		return err
	}
	chats, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	for _, chat := range chats {
		if err := s.notify(ctx, b, chat, "automation", fmt.Sprint(id), body, nil); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) monitor(ctx context.Context, b, tenant uuid.UUID) error {
	probes := map[string]Probe{"postgres": s.pool.Ping}
	for name, probe := range s.Ops.Probes {
		probes[name] = probe
	}
	if s.Ops.Telegram != nil {
		probes["telegram"] = func(ctx context.Context) error { return s.Ops.Telegram(ctx, tenant, b) }
	}
	if s.Ops.SMTPHost != "" {
		probes["smtp_tcp"] = func(ctx context.Context) error {
			conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(s.Ops.SMTPHost, fmt.Sprint(s.Ops.SMTPPort)))
			if err == nil {
				conn.Close()
			}
			return err
		}
	}
	for name, probe := range probes {
		start := time.Now()
		sub, stop := context.WithTimeout(ctx, 6*time.Second)
		err := probe(sub)
		stop()
		outcome := "ok"
		if err != nil {
			outcome = "unavailable"
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err = s.tx.Do(ctx, func(ctx context.Context) error {
			var last string
			if err := s.q(ctx).QueryRow(ctx, "SELECT coalesce((SELECT outcome FROM support_checks WHERE bot_id=$1 AND kind=$2 ORDER BY id DESC LIMIT 1),'ok')", b, name).Scan(&last); err != nil {
				return err
			}
			if err := s.recordCheck(ctx, b, name, outcome, start); err != nil {
				return err
			}
			if last == outcome {
				return nil
			}
			title := "Сервис недоступен · "
			if outcome == "ok" {
				title = "Сервис восстановлен · "
			}
			return s.signal(ctx, b, "health", title+name)
		})
		if err != nil {
			return err
		}
	}
	return nil
}
func (s *Service) automate(ctx context.Context) error {
	if _, err := s.pool.Exec(ctx, "INSERT INTO support_automation(bot_id) SELECT id FROM bots WHERE is_active ON CONFLICT DO NOTHING"); err != nil {
		return err
	}
	rows, err := s.pool.Query(ctx, `SELECT b.id,b.tenant_id FROM support_automation a JOIN bots b ON b.id=a.bot_id AND b.is_active ORDER BY a.probed_at NULLS FIRST`)
	if err != nil {
		return err
	}
	type target struct{ Bot, Tenant uuid.UUID }
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[target])
	if err != nil {
		return err
	}
	var result error
	for _, t := range all {
		result = errors.Join(result, s.learn(ctx, t.Bot))
		if len(s.Ops.Probes) == 0 {
			continue
		}
		r, err := s.pool.Exec(ctx, "UPDATE support_automation SET probed_at=now() WHERE bot_id=$1 AND (probed_at IS NULL OR probed_at<=now()-interval '5 minutes')", t.Bot)
		if err != nil {
			return err
		}
		if r.RowsAffected() > 0 {
			result = errors.Join(result, s.monitor(ctx, t.Bot, t.Tenant))
		}
	}
	_, err = s.pool.Exec(ctx, "DELETE FROM support_checks WHERE checked_at<now()-interval '30 days'")
	return errors.Join(result, err)
}
func (s *Service) automationRoutes(g *gin.RouterGroup, owner gin.HandlerFunc) {
	g.GET("/automation", owner, func(c *gin.Context) {
		var snapshot []byte
		err := s.pool.QueryRow(c.Request.Context(), `SELECT jsonb_build_object(
 'learning',coalesce(a.learning,true),'alerts',coalesce(a.alerts,false),'checked',a.probed_at,'last_scan',a.learned_at,
 'signals',(SELECT coalesce(jsonb_agg(x),'[]') FROM (SELECT id,kind,body,created_at FROM support_signals WHERE bot_id=$1 ORDER BY id DESC LIMIT 30)x),
 'topics',(SELECT coalesce(jsonb_agg(x),'[]') FROM (SELECT topic,question,answer,votes,state,published_at,removed_at FROM support_faq WHERE bot_id=$1 ORDER BY published_at DESC)x),
 'progress',(SELECT coalesce(jsonb_agg(x),'[]') FROM (SELECT topic,count(*) AS votes,count(distinct answer)>1 AS conflict FROM support_votes WHERE bot_id=$1 GROUP BY topic)x))
 FROM (SELECT 1) dummy LEFT JOIN support_automation a ON a.bot_id=$1`, botID(c)).Scan(&snapshot)
		if err != nil {
			reply(c, nil, err)
			return
		}
		var raw map[string]any
		if err = json.Unmarshal(snapshot, &raw); err != nil {
			reply(c, nil, err)
			return
		}
		labels := map[string]string{}
		for k, v := range facts {
			labels[k] = v.title
		}
		raw["labels"] = labels
		reply(c, raw, nil)
	})
	g.PUT("/automation", owner, func(c *gin.Context) {
		var in struct {
			Alerts   *bool `json:"alerts"`
			Learning *bool `json:"learning"`
		}
		if !body(c, &in) {
			return
		}
		if in.Alerts == nil && in.Learning == nil {
			invalid(c, "Выберите параметр")
			return
		}
		err := s.tx.Do(c.Request.Context(), func(ctx context.Context) error {
			_, err := s.q(ctx).Exec(ctx, `INSERT INTO support_automation(bot_id,alerts,learning) VALUES($1,coalesce($2::boolean,false),coalesce($3::boolean,true))
 ON CONFLICT(bot_id) DO UPDATE SET alerts=coalesce($2,support_automation.alerts), learning=coalesce($3,support_automation.learning),since=CASE WHEN NOT support_automation.learning AND $3 THEN now() ELSE support_automation.since END`, botID(c), in.Alerts, in.Learning)
			if err == nil && in.Learning != nil && !*in.Learning {
				_, err = s.q(ctx).Exec(ctx, "DELETE FROM support_votes WHERE bot_id=$1", botID(c))
			}
			return err
		})
		reply(c, gin.H{"saved": true}, err)
	})
	g.POST("/faq/:topic/withdraw", owner, func(c *gin.Context) {
		var title string
		err := s.pool.QueryRow(c.Request.Context(), "UPDATE support_faq SET state='withdrawn',removed_at=now() WHERE bot_id=$1 AND topic=$2 AND state<>'withdrawn' RETURNING question", botID(c), c.Param("topic")).Scan(&title)
		reply(c, gin.H{"question": title}, err)
	})
}
