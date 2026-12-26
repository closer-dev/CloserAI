package support

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"closerai/internal/kernel"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

type guideStep struct {
	Question string `json:"question" binding:"required,max=400"`
	Yes      string `json:"yes" binding:"required"`
	No       string `json:"no" binding:"required"`
}
type guide struct {
	Title    string               `json:"title" binding:"required,max=120"`
	Keywords []string             `json:"keywords" binding:"min=1,max=20,dive,min=2,max=100"`
	Start    string               `json:"start" binding:"required"`
	Steps    map[string]guideStep `json:"steps" binding:"min=1,max=12,dive"`
}

func (g guide) validate() bool {
	seen := map[string]int{}
	var visit func(string) bool
	visit = func(id string) bool {
		if id == "solved" || id == "operator" {
			return true
		}
		step, ok := g.Steps[id]
		if !ok || !codePattern.MatchString(id) || strings.TrimSpace(step.Question) == "" || seen[id] == 1 {
			return false
		}
		if seen[id] == 2 {
			return true
		}
		seen[id] = 1
		if !visit(step.Yes) || !visit(step.No) {
			return false
		}
		seen[id] = 2
		return true
	}
	return len(g.Steps) > 0 && visit(g.Start) && len(seen) == len(g.Steps)
}
func (s *Service) guideRoutes(g *gin.RouterGroup, owner gin.HandlerFunc) {
	g.PUT("/guides/:code", owner, func(c *gin.Context) {
		var v guide
		if !body(c, &v) {
			return
		}
		code := c.Param("code")
		if !codePattern.MatchString(code) || !v.validate() {
			invalid(c, "проверьте переходы: каждый шаг должен вести к результату без циклов")
			return
		}
		data, err := json.Marshal(v)
		if err == nil {
			_, err = s.pool.Exec(c.Request.Context(), `INSERT INTO support_guides(bot_id,code,title,keywords,definition) VALUES($1,$2,$3,$4,$5)
		ON CONFLICT(bot_id,code) DO UPDATE SET title=excluded.title,keywords=excluded.keywords,definition=excluded.definition`, botID(c), code, v.Title, v.Keywords, data)
		}
		reply(c, gin.H{"code": code}, err)
	})
}
func (s *Service) diagnostic(ctx context.Context, c kernel.SupportChat, text, cmd string, args []string) (kernel.SupportReply, error) {
	q := s.q(ctx)
	var title, step, model string
	var data []byte
	var history []string
	err := q.QueryRow(ctx, "SELECT title,definition,step,model,history FROM support_diagnoses WHERE conversation_id=$1", c.ConversationID).Scan(&title, &data, &step, &model, &history)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return kernel.SupportReply{}, err
	}
	if step == "" {
		if cmd == "/diagnose" && len(args) == 0 {
			rows, err := q.Query(ctx, "SELECT code,title FROM support_guides WHERE bot_id=$1 ORDER BY title LIMIT 30", c.BotID)
			if err != nil {
				return kernel.SupportReply{}, err
			}
			defer rows.Close()
			var list []string
			var keys [][]string
			for rows.Next() {
				var k, t string
				if err := rows.Scan(&k, &t); err != nil {
					return kernel.SupportReply{}, err
				}
				list = append(list, k+" · "+t)
				keys = append(keys, []string{"/diagnose " + k})
			}
			if len(list) == 0 {
				return say("Диагностические инструкции пока не опубликованы."), rows.Err()
			}
			return say(strings.Join(list, "\n"), keys...), rows.Err()
		}
		code := ""
		if cmd == "/diagnose" && len(args) == 1 {
			code = args[0]
		}
		err = q.QueryRow(ctx, `SELECT title,definition FROM support_guides WHERE bot_id=$1 AND (code=$2 OR ($2='' AND EXISTS(SELECT FROM unnest(keywords) k WHERE trim(k)<>'' AND strpos(closer_lower($3),closer_lower(trim(k)))>0))) ORDER BY code LIMIT 1`, c.BotID, code, text).Scan(&title, &data)
		if errors.Is(err, pgx.ErrNoRows) {
			if cmd == "/diagnose" {
				return say("Инструкция не найдена. Откройте /diagnose."), nil
			}
			return kernel.SupportReply{}, nil
		}
		if err != nil {
			return kernel.SupportReply{}, err
		}
		_, err = q.Exec(ctx, "INSERT INTO support_diagnoses(conversation_id,title,definition,step) VALUES($1,$2,$3,'@model')", c.ConversationID, title, data)
		return say(title + "\nУкажите модель устройства. Если она неизвестна, напишите «не знаю»."), err
	}
	if cmd == "/cancel" || cmd == "/stopdiagnosis" {
		_, err = q.Exec(ctx, "DELETE FROM support_diagnoses WHERE conversation_id=$1", c.ConversationID)
		return say("Диагностика отменена."), err
	}
	var g guide
	if err := json.Unmarshal(data, &g); err != nil {
		return kernel.SupportReply{}, err
	}
	escalate := kernel.RequestsOperator(text)
	target := step
	if !escalate {
		switch {
		case cmd == "/diagnose": // replay current step
		case strings.HasPrefix(cmd, "/") && cmd != "/yes" && cmd != "/no":
			return kernel.SupportReply{}, nil
		case step == "@model":
			if utf8.RuneCountInString(text) > 100 {
				return say("Укажите только модель, до 100 символов."), nil
			}
			model = text
			target = g.Start
		default:
			v := strings.ToLower(strings.Trim(text, " .!"))
			cur := g.Steps[step]
			switch v {
			case "да", "/yes":
				target = cur.Yes
				history = append(history, cur.Question+" — да")
			case "нет", "/no":
				target = cur.No
				history = append(history, cur.Question+" — нет")
			}
		}
	}
	if escalate {
		target = "operator"
	}
	switch target {
	case "solved", "operator":
		if _, err := q.Exec(ctx, "DELETE FROM support_diagnoses WHERE conversation_id=$1", c.ConversationID); err != nil {
			return kernel.SupportReply{}, err
		}
		if target == "solved" {
			return say("Проверка завершена. Если проблема повторится, напишите в этот чат."), nil
		}
		summary := fmt.Sprintf("Подключаю специалиста.\nПроблема: %s\nМодель: %s\nПроверки:\n%s", title, model, strings.Join(history, "\n"))
		return kernel.SupportReply{Text: summary, Handoff: true}, nil
	case "@model":
		return say("Укажите модель устройства."), nil
	}
	if target != step {
		_, err = q.Exec(ctx, "UPDATE support_diagnoses SET model=$2,step=$3,history=$4 WHERE conversation_id=$1", c.ConversationID, model, target, history)
		if err != nil {
			return kernel.SupportReply{}, err
		}
	}
	return say(g.Steps[target].Question, []string{"Да", "Нет"}, []string{"/operator", "/stopdiagnosis"}), nil
}
