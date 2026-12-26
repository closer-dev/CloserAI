package support

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"runtime/debug"
	"strings"
	"time"

	"closerai/internal/kernel"
	"closerai/internal/kernel/channel"
	"closerai/internal/platform/httpx"
	"closerai/internal/platform/limits"
	"closerai/internal/platform/llm"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type Operations struct {
	Probes                  map[string]Probe
	ProbeBackup             *llm.Journal
	Embed, Backup, SMTPHost string
	SMTPPort                int
	Secure                  bool
	Budget                  int64
	Telegram                func(context.Context, uuid.UUID, uuid.UUID) error
}

func Revision() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" {
				return setting.Value[:min(12, len(setting.Value))]
			}
		}
		if info.Main.Version != "" {
			return info.Main.Version
		}
	}
	return "dev"
}

func (s *Service) operationsRoutes(g *gin.RouterGroup, identity func(*gin.Context) kernel.Identity, owner gin.HandlerFunc) {
	g.GET("/operations", owner, func(c *gin.Context) {
		ctx := c.Request.Context()
		u, b := identity(c), botID(c)
		var snapshot []byte
		err := s.pool.QueryRow(ctx, `SELECT jsonb_build_object(
   'schema',(SELECT max(version_id) FROM goose_db_version WHERE is_applied),
   'managed_backup',(SELECT left(provisioned_in,12) FROM support_routes WHERE bot_id=$1 AND profile=$3),
   'backup_enabled', EXISTS(SELECT FROM support_routes WHERE bot_id=$1 AND profile=$3),
   'spent', coalesce((SELECT spent FROM generation_budgets WHERE tenant_id=$2 AND day=(now() AT TIME ZONE 'UTC')::date),0),
   'verified', (SELECT count(*) FROM users WHERE tenant_id=$2 AND is_active AND role='operator' AND email_verified_at IS NOT NULL),
   'docs',(SELECT count(*) FROM documents d WHERE d.tenant_id=$2 AND d.telegram_bot_id IS NULL AND d.status='ready' AND d.revision_state='active' AND team_document_visible($2,$1,d.id)),
   'last_ok',(SELECT max(started) FROM model_attempts WHERE bot_id=$1 AND state='ok' AND purpose IN ('chat','series','sandbox')),
   'history',(SELECT coalesce(jsonb_agg(a),'[]') FROM (SELECT started,model,purpose,elapsed_ms,state,fallback_reason,cost FROM model_attempts WHERE tenant_id=$2 AND bot_id=$1 ORDER BY started DESC LIMIT 15)a),
   'probes',(SELECT coalesce(jsonb_agg(a),'[]') FROM (SELECT * FROM (SELECT DISTINCT ON(kind) kind,elapsed_ms,checked_at,outcome FROM support_checks WHERE bot_id=$1 ORDER BY kind,checked_at DESC,id DESC)pr ORDER BY checked_at DESC LIMIT 64)a),
   'branches',(SELECT coalesce(jsonb_agg(a),'[]') FROM (SELECT code,title,address,hours FROM support_branches WHERE bot_id=$1 ORDER BY title)a),
   'guides',(SELECT coalesce(jsonb_agg(a),'[]') FROM (SELECT code,title,keywords,definition FROM support_guides WHERE bot_id=$1 ORDER BY title)a),
   'widget',(SELECT public_id FROM support_widgets WHERE bot_id=$1),
   'remind',coalesce((SELECT remind_minutes FROM support_desk_settings WHERE bot_id=$1),10),
   'metrics',(SELECT jsonb_build_object('total',count(*),'accepted',count(*) FILTER(WHERE decision='accepted'),'edited',count(*) FILTER(WHERE decision='edited'),'declined',count(*) FILTER(WHERE decision='declined'),'review_seconds',round(avg(extract(epoch from decided_at-a.created_at))) ) FROM support_assists a JOIN conversations c ON c.id=a.conversation_id WHERE c.bot_id=$1 AND a.created_at>now()-interval '7 days'),
   'first_reply',(SELECT round(avg(extract(epoch from m.ts-c.created_at))) FROM conversations c JOIN LATERAL (SELECT min(created_at) AS ts FROM messages WHERE conversation_id=c.id AND sender='operator')m ON true WHERE c.bot_id=$1 AND c.created_at>now()-interval '7 days')
  )`, b, u.TenantID, s.Ops.Backup).Scan(&snapshot)
		if err != nil {
			httpx.Fail(c, err)
			return
		}
		c.JSON(200, gin.H{"snapshot": json.RawMessage(snapshot), "version": Revision(), "chat": s.Model, "embed": s.Ops.Embed, "backup": s.Ops.Backup, "budget": s.Ops.Budget, "https": s.Ops.Secure, "smtp": s.Ops.SMTPHost != ""})
	})
	g.PUT("/backup", owner, func(c *gin.Context) {
		var in struct {
			Profile string `json:"profile"`
		}
		if !body(c, &in) {
			return
		}
		ctx := c.Request.Context()
		var err error
		if in.Profile == "" {
			_, err = s.pool.Exec(ctx, "DELETE FROM support_routes WHERE bot_id=$1", botID(c))
		} else {
			if in.Profile != s.Ops.Backup || s.Ops.ProbeBackup == nil {
				invalid(c, "Настройки поставщика изменились")
				return
			}
			u, b := identity(c), botID(c)
			check, cancel := context.WithTimeout(llm.WithOperation(limits.WithTenant(ctx, u.TenantID), u.TenantID, b, llm.Sandbox, uuid.New()), 12*time.Second)
			defer cancel()
			start := time.Now()
			result, e := s.Ops.ProbeBackup.Chat(check, []llm.Message{{Role: llm.RoleUser, Content: "Reply only with OK."}}, llm.ChatOptions{MaxTokens: 32})
			outcome := "ok"
			if e != nil || !strings.EqualFold(strings.TrimSpace(result), "ok") {
				outcome = "unavailable"
			}
			if err := s.recordCheck(ctx, b, "backup", outcome, start); err != nil {
				reply(c, nil, err)
				return
			}
			if outcome != "ok" {
				httpx.Fail(c, httpx.NewError(503, "Резерв не прошёл пробный запрос. Проверьте доступ и лимит."))
				return
			}
			_, err = s.pool.Exec(ctx, `INSERT INTO support_routes(bot_id,profile,approved_by) VALUES($1,$2,$3) ON CONFLICT(bot_id) DO UPDATE SET profile=excluded.profile,approved_by=excluded.approved_by,provisioned_in=NULL`, botID(c), in.Profile, identity(c).UserID)
		}
		reply(c, gin.H{"enabled": in.Profile != ""}, err)
	})
	g.POST("/check-live", owner, func(c *gin.Context) {
		var in struct {
			Question string `json:"question" binding:"max=500"`
			Expected string `json:"expected" binding:"max=200"`
			Delivery bool   `json:"delivery"`
		}
		if !body(c, &in) {
			return
		}
		if !in.Delivery && (strings.TrimSpace(in.Question) == "") != (strings.TrimSpace(in.Expected) == "") {
			invalid(c, "Укажите и вопрос, и ожидаемый факт")
			return
		}
		b, u := botID(c), identity(c)
		ctx, cancel := context.WithTimeout(limits.WithTenant(c.Request.Context(), u.TenantID), 65*time.Second)
		defer cancel()
		if in.Delivery {
			var chat int64
			if err := s.pool.QueryRow(ctx, "SELECT chat_id FROM support_staff WHERE bot_id=$1 AND user_id=$2", b, u.UserID).Scan(&chat); err != nil {
				invalid(c, "Сначала подключите свой Telegram в разделе «Очередь»")
				return
			}
			start := time.Now()
			_, err := s.sender.Send(ctx, b, chat, "Проверка доставки CloserAI. Ответ не требуется.", channel.Presentation{})
			result := "ok"
			if err != nil {
				result = "unavailable"
			}
			reply(c, gin.H{"delivery": result}, s.recordCheck(ctx, b, "delivery", result, start))
			return
		}
		check := func(kind string, probe func(context.Context) error) error {
			timeout := 5 * time.Second
			if kind == "embed" {
				timeout = 22 * time.Second
			}
			sub, done := context.WithTimeout(ctx, timeout)
			defer done()
			start := time.Now()
			result := "ok"
			if err := probe(sub); err != nil {
				result = "unavailable"
			}
			return s.recordCheck(ctx, b, kind, result, start)
		}
		if s.Ops.Telegram != nil {
			if err := check("telegram", func(x context.Context) error { return s.Ops.Telegram(x, u.TenantID, b) }); err != nil {
				httpx.Fail(c, err)
				return
			}
		}
		if s.Ops.SMTPHost != "" {
			if err := check("smtp_tcp", func(x context.Context) error {
				conn, err := (&net.Dialer{}).DialContext(x, "tcp", net.JoinHostPort(s.Ops.SMTPHost, fmt.Sprint(s.Ops.SMTPPort)))
				if err == nil {
					conn.Close()
				}
				return err
			}); err != nil {
				httpx.Fail(c, err)
				return
			}
		}
		if err := check("embed", func(x context.Context) error {
			v, err := s.model.Embed(x, []string{"Проверка поиска"})
			if err != nil || len(v) != 1 {
				return fmt.Errorf("embed")
			}
			return llm.ValidateEmbedding(v[0])
		}); err != nil {
			httpx.Fail(c, err)
			return
		}
		start := time.Now()
		result := "skipped"
		var text string
		if strings.TrimSpace(in.Question) != "" && strings.TrimSpace(in.Expected) != "" {
			a, err := s.PolicyAnswer(llm.WithOperation(ctx, u.TenantID, b, llm.Sandbox, uuid.New()), b, u.TenantID, uuid.Nil, in.Question)
			text = a.Text
			switch {
			case err != nil:
				result = "unavailable"
			case a.Handoff:
				result = "handoff"
			case len(a.Sources) == 0 || !kernel.ConditionMatch(text, in.Expected) || !citedFact(a.Sources, in.Expected):
				result = "mismatch"
			default:
				result = "match"
			}
		}
		reply(c, gin.H{"outcome": result, "answer": text}, s.recordCheck(ctx, b, "rag", result, start))
	})
}
func (s *Service) recordCheck(ctx context.Context, b uuid.UUID, kind, outcome string, start time.Time) error {
	_, err := s.q(ctx).Exec(ctx, "INSERT INTO support_checks(bot_id,kind,outcome,elapsed_ms) VALUES($1,$2,$3,$4)", b, kind, outcome, time.Since(start).Milliseconds())
	return err
}

func citedFact(sources []kernel.Source, expected string) bool {
	for _, source := range sources {
		if kernel.ConditionMatch(source.Content, expected) {
			return true
		}
	}
	return false
}
