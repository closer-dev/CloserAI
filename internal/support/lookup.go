package support

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"closerai/internal/kernel"
	"closerai/internal/platform/lookup"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

type toolState struct {
	lookup.Description
	Enabled  bool       `json:"enabled"`
	Selected []int32    `json:"selected"`
	LastOK   *time.Time `json:"last_ok"`
	Staff    bool       `json:"staff_visible"`
	Profile  string     `json:"profile"`
}

func (s *Service) toolRoutes(g *gin.RouterGroup, identity func(*gin.Context) kernel.Identity, owner gin.HandlerFunc) {
	configure := func(c *gin.Context) {
		var v struct {
			Staff     bool    `json:"staff_visible"`
			Fields    []int32 `json:"fields" binding:"required,min=1,max=6"`
			Reference string  `json:"reference" binding:"max=48"`
			Profile   string  `json:"profile"`
		}
		if !body(c, &v) {
			return
		}
		b, u, code, ctx := botID(c), identity(c), c.Param("code"), c.Request.Context()
		for _, t := range s.Tools[b] {
			if t.Tenant() != u.TenantID || t.Description().Code != code {
				continue
			}
			subset, err := t.Select(v.Fields)
			if err != nil || v.Profile != t.Profile() {
				invalid(c, "Проверьте набор полей и версию источника")
				return
			}
			if c.Request.Method == "PUT" {
				_, err = s.pool.Exec(ctx, `INSERT INTO support_data_tools(tenant_id,bot_id,code,fingerprint,approved_by,selected,staff_visible) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(bot_id,code) DO UPDATE SET fingerprint=excluded.fingerprint,approved_by=excluded.approved_by,approved_at=now(),selected=excluded.selected,staff_visible=excluded.staff_visible`, u.TenantID, b, code, t.Fingerprint(), u.UserID, v.Fields, v.Staff)
				reply(c, gin.H{"enabled": true}, err)
				return
			}
			if !t.ValidReference(v.Reference) {
				invalid(c, "Проверьте номер записи")
				return
			}
			var chat int64
			err = s.pool.QueryRow(ctx, "SELECT chat_id FROM support_staff WHERE bot_id=$1 AND user_id=$2 AND chat_id>0", b, u.UserID).Scan(&chat)
			if errors.Is(err, pgx.ErrNoRows) {
				invalid(c, "Сначала привяжите личный Telegram в разделе Очередь")
				return
			}
			if err != nil {
				reply(c, nil, err)
				return
			}
			c.Header("Cache-Control", "no-store")
			start := time.Now()
			result, err := subset.Read(ctx, chat, v.Reference)
			outcome := "ok"
			if errors.Is(err, lookup.ErrMissing) {
				outcome = "missing"
			} else if err != nil {
				outcome = "unavailable"
			}
			reply(c, gin.H{"outcome": outcome, "result": result}, s.recordCheck(ctx, b, "data:"+code, outcome, start))
			return
		}
		reply(c, nil, pgx.ErrNoRows)
	}
	g.POST("/tools/:code/check", owner, configure)
	g.PUT("/tools/:code/approve", owner, configure)
	g.GET("/tools", owner, func(c *gin.Context) {
		b, tenant := botID(c), identity(c).TenantID
		list := []toolState{}
		for _, t := range s.Tools[b] {
			if t.Tenant() != tenant {
				continue
			}
			d := t.Description()
			state := toolState{Description: d, Profile: t.Profile()}
			err := s.pool.QueryRow(c.Request.Context(), `SELECT t.code IS NOT NULL,t.selected,coalesce(t.staff_visible,false),(SELECT max(checked_at) FROM support_checks WHERE bot_id=$1 AND kind='data:'||$3 AND outcome='ok') FROM (SELECT 1) a LEFT JOIN support_data_tools t ON t.bot_id=$1 AND t.tenant_id=$2 AND t.code=$3 AND t.fingerprint=$4`, b, tenant, d.Code, t.Fingerprint()).Scan(&state.Enabled, &state.Selected, &state.Staff, &state.LastOK)
			if err != nil {
				reply(c, nil, err)
				return
			}
			list = append(list, state)
		}
		reply(c, list, nil)
	})
	g.PUT("/tools/:code", owner, func(c *gin.Context) {
		b, actor := botID(c), identity(c)
		var v struct {
			Enabled *bool `json:"enabled"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 256))
		dec.DisallowUnknownFields()
		if dec.Decode(&v) != nil || v.Enabled == nil || dec.Decode(new(any)) != io.EOF {
			invalid(c, "Укажите только enabled")
			return
		}
		for _, t := range s.Tools[b] {
			if t.Tenant() != actor.TenantID || t.Description().Code != c.Param("code") {
				continue
			}
			ctx := c.Request.Context()
			var err error
			if *v.Enabled {
				_, err = s.pool.Exec(ctx, `INSERT INTO support_data_tools(tenant_id,bot_id,code,fingerprint,approved_by)
      VALUES($1,$2,$3,$4,$5) ON CONFLICT(bot_id,code) DO UPDATE SET fingerprint=excluded.fingerprint,approved_by=excluded.approved_by,approved_at=now(),staff_visible=support_data_tools.staff_visible AND support_data_tools.fingerprint=excluded.fingerprint,selected=CASE WHEN support_data_tools.fingerprint=excluded.fingerprint THEN support_data_tools.selected END`,
					actor.TenantID, b, c.Param("code"), t.Fingerprint(), actor.UserID)
			} else {
				_, err = s.pool.Exec(ctx, "DELETE FROM support_data_tools WHERE tenant_id=$1 AND bot_id=$2 AND code=$3", actor.TenantID, b, c.Param("code"))
			}
			reply(c, toolState{Description: t.Description(), Enabled: *v.Enabled}, err)
			return
		}
		reply(c, nil, pgx.ErrNoRows)
	})
}

const toolOff = "Этот инструмент недоступен. Обратитесь к оператору."

func (s *Service) prepareLookup(ctx context.Context, c kernel.SupportChat, text string) (kernel.SupportReply, error) {
	for _, t := range s.Tools[c.BotID] {
		if t.Tenant() != c.TenantID {
			continue
		}
		arg, ok := t.Match(text)
		if !ok {
			continue
		}
		d := t.Description()
		var enabled bool
		err := s.q(ctx).QueryRow(ctx, `SELECT EXISTS(SELECT FROM support_data_tools WHERE tenant_id=$1 AND bot_id=$2 AND code=$3 AND fingerprint=$4)`, c.TenantID, c.BotID, d.Code, t.Fingerprint()).Scan(&enabled)
		if err != nil {
			return kernel.SupportReply{}, err
		}
		if !enabled {
			continue
		}
		if !t.ValidReference(arg) {
			hint := "/lookup " + d.Code
			if d.Reference {
				hint += " НОМЕР"
			}
			return say("Формат запроса — " + hint), nil
		}
		return kernel.SupportReply{Text: toolOff, Lookup: t.Fingerprint()}, nil
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(text)), "/lookup") {
		return say(toolOff), nil
	}
	return kernel.SupportReply{}, nil
}

// Called under the delivery transaction. A disabled tool or changed policy must
// never execute a previously queued request. Serialize revocation with sending.
func (s *Service) ResolveLookup(ctx context.Context, c kernel.SupportChat, text, hash string) (string, error) {
	if c.Status != kernel.StatusBot || c.ChatID <= 0 {
		return toolOff, nil
	}
	for _, t := range s.Tools[c.BotID] {
		if t.Tenant() != c.TenantID || t.Fingerprint() != hash {
			continue
		}
		arg, matched := t.Match(text)
		if !matched || !t.ValidReference(arg) {
			return toolOff, nil
		}
		var selected []int32
		d := t.Description()
		err := s.q(ctx).QueryRow(ctx, `SELECT t.selected FROM support_data_tools t JOIN customers c ON c.tenant_id=t.tenant_id
   WHERE t.tenant_id=$1 AND t.bot_id=$2 AND t.code=$3 AND t.fingerprint=$4 AND c.id=$5 AND c.tg_user_id=$6 FOR SHARE OF t`,
			c.TenantID, c.BotID, d.Code, hash, c.CustomerID, c.ChatID).Scan(&selected)
		if errors.Is(err, pgx.ErrNoRows) {
			return toolOff, nil
		}
		if err != nil {
			return "", err
		}
		if selected != nil {
			t, err = t.Select(selected)
			if err != nil {
				return toolOff, nil
			}
		}
		start := time.Now()
		result, err := t.Read(ctx, c.ChatID, arg)
		outcome := "ok"
		switch {
		case errors.Is(err, lookup.ErrMissing):
			outcome = "missing"
			result = "Не удалось найти одну доступную запись. Проверьте номер или обратитесь к оператору."
		case err != nil:
			outcome = "unavailable"
			result = "Источник временно недоступен. Попробуйте позже или обратитесь к оператору."
		}
		if err := s.recordCheck(ctx, c.BotID, "data:"+d.Code, outcome, start); err != nil {
			return "", err
		}
		slog.Info("customer lookup", "bot", c.BotID, "tool", d.Code, "outcome", outcome, "ms", time.Since(start).Milliseconds())
		return kernel.LookupPrefix + result, nil
	}
	return toolOff, nil
}

// A customer cannot be selected by the browser. Pin both the conversation
// assignment and the current grant for the entire (bounded) external read.
func (s *Service) staffData(c *gin.Context, u kernel.Identity) {
	var v struct {
		Reference string `json:"reference" binding:"max=48"`
	}
	if !body(c, &v) {
		return
	}
	b := botID(c)
	for _, t := range s.Tools[b] {
		d := t.Description()
		if t.Tenant() != u.TenantID || d.Code != c.Param("code") {
			continue
		}
		if !t.ValidReference(v.Reference) {
			invalid(c, "Проверьте номер записи")
			return
		}
		var data gin.H
		err := s.tx.Do(c.Request.Context(), func(ctx context.Context) error {
			var selected []int32
			var chat int64
			err := s.q(ctx).QueryRow(ctx, `SELECT a.tg_user_id,t.selected FROM conversations c JOIN customers a ON a.id=c.customer_id AND c.tenant_id=a.tenant_id JOIN support_data_tools t ON c.bot_id=t.bot_id AND c.tenant_id=t.tenant_id WHERE c.id=$1 AND c.bot_id=$2 AND c.tenant_id=$3 AND c.status='operator' AND c.assigned_user_id=$4 AND a.tg_user_id>0 AND t.staff_visible AND t.code=$5 AND t.fingerprint=$6 FOR SHARE OF t,c`, caseID(c), b, u.TenantID, u.UserID, d.Code, t.Fingerprint()).Scan(&chat, &selected)
			if err != nil {
				return err
			}
			subset, err := t.Select(selected)
			if err != nil {
				return pgx.ErrNoRows
			}
			start := time.Now()
			result, err := subset.Read(ctx, chat, v.Reference)
			outcome := "ok"
			if errors.Is(err, lookup.ErrMissing) {
				outcome = "missing"
			} else if err != nil {
				outcome = "unavailable"
			}
			data = gin.H{"outcome": outcome, "result": result, "at": time.Now()}
			return s.recordCheck(ctx, b, "data:"+d.Code, outcome, start)
		})
		c.Header("Cache-Control", "no-store")
		reply(c, data, err)
		return
	}
	reply(c, nil, pgx.ErrNoRows)
}
