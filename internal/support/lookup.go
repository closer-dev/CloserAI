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
	Enabled bool `json:"enabled"`
}

func (s *Service) toolRoutes(g *gin.RouterGroup, identity func(*gin.Context) kernel.Identity, owner gin.HandlerFunc) {
	g.GET("/tools", owner, func(c *gin.Context) {
		b, tenant := botID(c), identity(c).TenantID
		list := []toolState{}
		for _, t := range s.Tools[b] {
			if t.Tenant() != tenant {
				continue
			}
			d := t.Description()
			var enabled bool
			err := s.pool.QueryRow(c.Request.Context(), `SELECT EXISTS(SELECT FROM support_data_tools WHERE bot_id=$1 AND tenant_id=$2 AND code=$3 AND fingerprint=$4)`, b, tenant, d.Code, t.Fingerprint()).Scan(&enabled)
			if err != nil {
				reply(c, nil, err)
				return
			}
			list = append(list, toolState{d, enabled})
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
      VALUES($1,$2,$3,$4,$5) ON CONFLICT(bot_id,code) DO UPDATE SET fingerprint=excluded.fingerprint,approved_by=excluded.approved_by,approved_at=now()`,
					actor.TenantID, b, c.Param("code"), t.Fingerprint(), actor.UserID)
			} else {
				_, err = s.pool.Exec(ctx, "DELETE FROM support_data_tools WHERE tenant_id=$1 AND bot_id=$2 AND code=$3", actor.TenantID, b, c.Param("code"))
			}
			reply(c, toolState{t.Description(), *v.Enabled}, err)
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
		var one int
		d := t.Description()
		err := s.q(ctx).QueryRow(ctx, `SELECT 1 FROM support_data_tools t JOIN customers c ON c.tenant_id=t.tenant_id
   WHERE t.tenant_id=$1 AND t.bot_id=$2 AND t.code=$3 AND t.fingerprint=$4 AND c.id=$5 AND c.tg_user_id=$6 FOR SHARE OF t`,
			c.TenantID, c.BotID, d.Code, hash, c.CustomerID, c.ChatID).Scan(&one)
		if errors.Is(err, pgx.ErrNoRows) {
			return toolOff, nil
		}
		if err != nil {
			return "", err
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
		slog.Info("customer lookup", "bot", c.BotID, "tool", d.Code, "outcome", outcome, "ms", time.Since(start).Milliseconds())
		return kernel.LookupPrefix + result, nil
	}
	return toolOff, nil
}
