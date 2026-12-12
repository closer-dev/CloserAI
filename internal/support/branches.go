package support

import (
	"closerai/internal/kernel"
	"context"
	"errors"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"regexp"
	"strings"
)

var branchQuestion = regexp.MustCompile(`(?i)(?:до скольки|часы работы|как добраться|по какому адресу|где находится|во сколько открыва|когда закрыва|график работы)`)

func (s *Service) branchRoutes(g *gin.RouterGroup, owner gin.HandlerFunc) {
	g.PUT("/branches/:code", owner, func(c *gin.Context) {
		var v struct {
			Title   string `json:"title" binding:"required,max=120"`
			Address string `json:"address" binding:"required,max=300"`
			Hours   string `json:"hours" binding:"required,max=600"`
		}
		if !body(c, &v) {
			return
		}
		code := c.Param("code")
		if !codePattern.MatchString(code) {
			invalid(c, "нужен код филиала")
			return
		}
		_, err := s.pool.Exec(c.Request.Context(), `INSERT INTO support_branches(bot_id,code,title,address,hours) VALUES($1,$2,$3,$4,$5) ON CONFLICT(bot_id,code) DO UPDATE SET title=excluded.title,address=excluded.address,hours=excluded.hours`, botID(c), code, v.Title, v.Address, v.Hours)
		reply(c, gin.H{"code": code}, err)
	})
}
func (s *Service) branch(ctx context.Context, c kernel.SupportChat, text, cmd string, args []string) (kernel.SupportReply, error) {
	if cmd != "/branch" && !branchQuestion.MatchString(text) {
		return kernel.SupportReply{}, nil
	}
	q := s.q(ctx)
	var title, address, hours string
	var err error
	if cmd == "/branch" && len(args) == 1 {
		err = q.QueryRow(ctx, `WITH selected AS(SELECT * FROM support_branches WHERE bot_id=$1 AND code=$2),saved AS(
		INSERT INTO support_branch_choice(conversation_id,branch_id) SELECT $3,id FROM selected ON CONFLICT(conversation_id) DO UPDATE SET branch_id=excluded.branch_id,pending='') SELECT title,address,hours FROM selected`, c.BotID, args[0], c.ConversationID).Scan(&title, &address, &hours)
		if errors.Is(err, pgx.ErrNoRows) {
			return say("Филиал не найден. Список доступен в /branch."), nil
		}
	} else if cmd != "/branch" {
		err = q.QueryRow(ctx, `SELECT b.title,b.address,b.hours FROM support_branch_choice c JOIN support_branches b ON b.id=c.branch_id WHERE c.conversation_id=$1 AND b.bot_id=$2`, c.ConversationID, c.BotID).Scan(&title, &address, &hours)
		if errors.Is(err, pgx.ErrNoRows) {
			err = nil
		}
	}
	if err != nil {
		return kernel.SupportReply{}, err
	}
	if title != "" {
		return say(title + "\n" + address + "\nЧасы работы: " + hours + "\nВыбрать другой филиал: /branch."), nil
	}
	rows, err := q.Query(ctx, "SELECT code,title FROM support_branches WHERE bot_id=$1 ORDER BY title LIMIT 40", c.BotID)
	if err != nil {
		return kernel.SupportReply{}, err
	}
	defer rows.Close()
	var lines []string
	var buttons [][]string
	for rows.Next() {
		var code, title string
		if err := rows.Scan(&code, &title); err != nil {
			return kernel.SupportReply{}, err
		}
		lines = append(lines, code+" · "+title)
		buttons = append(buttons, []string{"/branch " + code})
	}
	if err := rows.Err(); err != nil {
		return kernel.SupportReply{}, err
	}
	if len(lines) == 0 {
		if cmd == "/branch" {
			return say("Компания пока не добавила филиалы."), nil
		}
		return kernel.SupportReply{}, nil
	}
	return say("Какой филиал вас интересует?\n"+strings.Join(lines, "\n"), buttons...), nil
}
