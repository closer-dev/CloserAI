package support

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"closerai/internal/kernel"
	"closerai/internal/platform/httpx"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type rule struct {
	Phrase string `json:"phrase"`
	Action string `json:"action"`
	Answer string `json:"answer"`
}

func normalizePhrase(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
func validRules(rules []rule) bool {
	if rules == nil || len(rules) > 24 {
		return false
	}
	seen := map[string]bool{}
	for _, r := range rules {
		key := normalizePhrase(r.Phrase)
		if seen[key] || utf8.RuneCountInString(key) < 3 || utf8.RuneCountInString(r.Phrase) > 120 || strings.HasPrefix(key, "/") || kernel.RequestsOperator(key) {
			return false
		}
		seen[key] = true
		switch r.Action {
		case "reply":
			if strings.TrimSpace(r.Answer) == "" || utf8.RuneCountInString(r.Answer) > 1500 {
				return false
			}
		case "order", "staff", "booking", "diagnosis":
			if r.Answer != "" {
				return false
			}
		default:
			return false
		}
	}
	return true
}
func chooseRule(rules []rule, text string) rule {
	if kernel.RequestsOperator(text) {
		return rule{Action: "staff"}
	}
	for _, r := range rules {
		if normalizePhrase(r.Phrase) == normalizePhrase(text) {
			return r
		}
	}
	return rule{}
}
func (s *Service) flow(ctx context.Context, b uuid.UUID, text string) (rule, error) {
	var rules []rule
	err := s.q(ctx).QueryRow(ctx, "SELECT rules FROM support_flows WHERE bot_id=$1 ORDER BY version DESC LIMIT 1", b).Scan(&rules)
	if errors.Is(err, pgx.ErrNoRows) {
		return rule{}, nil
	}
	if err != nil {
		return rule{}, err
	}
	return chooseRule(rules, text), nil
}
func (s *Service) flowRoutes(g *gin.RouterGroup, owner gin.HandlerFunc, identity func(*gin.Context) kernel.Identity) {
	g.GET("/flows", owner, func(c *gin.Context) {
		rows, err := s.pool.Query(c.Request.Context(), "SELECT version,published_at,rules FROM support_flows WHERE bot_id=$1 ORDER BY version DESC LIMIT 15", botID(c))
		if err != nil {
			httpx.Fail(c, err)
			return
		}
		entries, err := pgx.CollectRows(rows, pgx.RowToMap)
		reply(c, entries, err)
	})
	g.POST("/flows", owner, func(c *gin.Context) {
		var in struct {
			Base    int    `json:"base"`
			Rules   []rule `json:"rules"`
			Test    string `json:"test"`
			Publish bool   `json:"publish"`
		}
		if !body(c, &in) {
			return
		}
		if !validRules(in.Rules) {
			invalid(c, "Проверьте фразы и ответы. Команды, повторы и просьбы об операторе зарезервированы.")
			return
		}
		if !in.Publish {
			c.JSON(200, chooseRule(in.Rules, in.Test))
			return
		}
		raw, _ := json.Marshal(in.Rules)
		var version int
		err := s.pool.QueryRow(c.Request.Context(), `INSERT INTO support_flows(bot_id,version,rules,published_by)
   SELECT $1,$2::integer+1,$3,$4 WHERE coalesce((SELECT max(version) FROM support_flows WHERE bot_id=$1),0)=$2 ON CONFLICT DO NOTHING RETURNING version`, botID(c), in.Base, raw, identity(c).UserID).Scan(&version)
		if errors.Is(err, pgx.ErrNoRows) {
			err = httpx.NewError(409, "Появилась другая версия. Обновите редактор.")
		}
		reply(c, gin.H{"version": version}, err)
	})
	g.PUT("/widget", owner, func(c *gin.Context) {
		var v struct {
			Enabled *bool `json:"enabled" binding:"required"`
		}
		if !body(c, &v) {
			return
		}
		var err error
		if *v.Enabled {
			_, err = s.pool.Exec(c.Request.Context(), "INSERT INTO support_widgets(bot_id) VALUES($1) ON CONFLICT DO NOTHING", botID(c))
		} else {
			b := botID(c)
			err = s.expireVisitors(c.Request.Context(), &b)
		}
		reply(c, gin.H{"enabled": *v.Enabled}, err)
	})
}
