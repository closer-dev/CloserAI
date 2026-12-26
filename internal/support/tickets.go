package support

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"closerai/internal/kernel"
	"closerai/internal/platform/httpx"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type ticketForm struct {
	Title        string     `json:"title" binding:"max=160"`
	Details      string     `json:"details" binding:"max=3000"`
	Category     string     `json:"category" binding:"max=50"`
	Conversation *uuid.UUID `json:"conversation_id"`
	Priority     string     `json:"priority" binding:"required,oneof=normal high urgent"`
	State        string     `json:"state" binding:"omitempty,oneof=new working waiting resolved closed"`
	Version      int        `json:"version"`
	Assignee     *uuid.UUID `json:"assignee"`
	Due          *time.Time `json:"due_at"`
	Note         string     `json:"note" binding:"max=1200"`
}

func (s *Service) ticketRoutes(g *gin.RouterGroup, identity func(*gin.Context) kernel.Identity) {
	g.GET("/tickets", func(c *gin.Context) {
		u := identity(c)
		var snapshot []byte
		before, _ := strconv.ParseInt(c.Query("before"), 10, 64)
		query := strings.TrimSpace(c.Query("q"))
		if len(query) > 500 {
			invalid(c, "Сократите запрос")
			return
		}
		err := s.pool.QueryRow(c.Request.Context(), `SELECT jsonb_build_object(
 'people',(SELECT coalesce(jsonb_agg(a),'[]') FROM (SELECT id,name FROM users WHERE tenant_id=$2 AND is_active ORDER BY name)a),
 'items',(SELECT coalesce(jsonb_agg(a ORDER BY a.number DESC),'[]') FROM (
 SELECT t.*,u.name,cu.first_name FROM support_tickets t LEFT JOIN users u ON t.assignee=u.id
 LEFT JOIN conversations c ON c.id=t.conversation_id LEFT JOIN customers cu ON cu.id=c.customer_id
 WHERE t.bot_id=$1 AND ($3::bigint=0 OR t.number<$3)
 AND ($4='' OR t.state=$4 OR ($4='open' AND t.state NOT IN ('closed','resolved')))
 AND ($5='' OR strpos(closer_lower(concat_ws(' ',t.title,t.number::text,t.details,t.category,cu.first_name,cu.username)),closer_lower($5))>0)
 AND (NOT $6 OR t.assignee=$7) AND (NOT $8 OR (t.state NOT IN ('resolved','closed') AND t.due_at<now()))
 ORDER BY t.number DESC LIMIT 51)a))`, botID(c), u.TenantID, before, c.Query("state"), query, c.Query("mine") == "1", u.UserID, c.Query("late") == "1").Scan(&snapshot)
		reply(c, json.RawMessage(snapshot), err)
	})
	g.GET("/tickets/:number", func(c *gin.Context) {
		n, err := strconv.ParseInt(c.Param("number"), 10, 64)
		if err != nil {
			invalid(c, "Неверный номер")
			return
		}
		var raw []byte
		err = s.pool.QueryRow(c.Request.Context(), `SELECT to_jsonb(t)||jsonb_build_object('events',(SELECT jsonb_agg(a ORDER BY a.version DESC) FROM (SELECT e.*,u.name AS actor_name,h.name AS assigned_name FROM support_ticket_events e LEFT JOIN users u ON e.actor=u.id LEFT JOIN users h ON e.assignee=h.id WHERE ticket=t.number)a)) FROM support_tickets t WHERE number=$1 AND bot_id=$2`, n, botID(c)).Scan(&raw)
		reply(c, json.RawMessage(raw), err)
	})
	change := func(c *gin.Context) {
		u, b := identity(c), botID(c)
		var f ticketForm
		if !body(c, &f) {
			return
		}
		create := c.Request.Method == http.MethodPost
		var n int64
		if create {
			f.Title = strings.TrimSpace(f.Title)
			f.Category = strings.TrimSpace(f.Category)
			if f.Title == "" || f.Category == "" || f.Due != nil && !f.Due.After(time.Now()) {
				invalid(c, "Проверьте название, категорию и срок")
				return
			}
			f.State = "new"
		} else {
			var err error
			n, err = strconv.ParseInt(c.Param("number"), 10, 64)
			if err != nil || f.Version <= 0 || f.State == "" || (f.State == "resolved" || f.State == "closed") && strings.TrimSpace(f.Note) == "" {
				invalid(c, "Укажите статус и результат при завершении")
				return
			}
		}
		err := s.tx.Do(c.Request.Context(), func(ctx context.Context) error {
			q := s.q(ctx)
			if f.Assignee != nil {
				var ok bool
				if err := q.QueryRow(ctx, "SELECT EXISTS(SELECT FROM users WHERE id=$1 AND tenant_id=$2 AND is_active)", f.Assignee, u.TenantID).Scan(&ok); err != nil {
					return err
				}
				if !ok {
					return httpx.NewError(400, "Исполнитель недоступен")
				}
			}
			var version int
			if create {
				err := q.QueryRow(ctx, `INSERT INTO support_tickets(bot_id,conversation_id,title,details,category,priority,author,assignee,due_at)
 SELECT $1,$2,$3,$4,$5,$6,$7,$8,$9 WHERE $2::uuid IS NULL OR EXISTS(SELECT FROM conversations WHERE id=$2 AND bot_id=$1) RETURNING number,version`, b, f.Conversation, f.Title, f.Details, f.Category, f.Priority, u.UserID, f.Assignee, f.Due).Scan(&n, &version)
				if err != nil {
					return err
				}
			} else {
				err := q.QueryRow(ctx, `UPDATE support_tickets SET state=$3,priority=$4,assignee=$5,due_at=$6,version=version+1,updated_at=now() WHERE number=$1 AND bot_id=$2 AND version=$7 AND ($8 OR assignee=$9 OR author=$9 OR (assignee IS NULL AND $5=$9)) RETURNING version`, n, b, f.State, f.Priority, f.Assignee, f.Due, f.Version, u.Role == kernel.RoleOwner, u.UserID).Scan(&version)
				if errors.Is(err, pgx.ErrNoRows) {
					return httpx.NewError(409, "Заявку обновили или она назначена другому сотруднику")
				}
				if err != nil {
					return err
				}
			}
			_, err := q.Exec(ctx, `INSERT INTO support_ticket_events(ticket,version,actor,state,assignee,priority,due_at,note) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, n, version, u.UserID, f.State, f.Assignee, f.Priority, f.Due, f.Note)
			return err
		})
		reply(c, gin.H{"number": n}, err)
	}
	g.POST("/tickets", change)
	g.PUT("/tickets/:number", change)
}

func (s *Service) customerHistory(c *gin.Context) {
	query := strings.TrimSpace(c.Query("q"))
	offset, err := strconv.Atoi(c.DefaultQuery("offset", "0"))
	if len(query) > 500 || err != nil || offset < 0 {
		invalid(c, "Проверьте параметры поиска")
		return
	}
	s.list(c, `SELECT a.id::text,a.last_message_at,a.status,v.summary,v.sentiment,v.needs_followup,
 (SELECT left(m.text,240) FROM messages m WHERE m.conversation_id=a.id AND m.sender<>'system' AND ($3='' OR strpos(closer_lower(m.text),closer_lower($3))>0) ORDER BY m.id DESC LIMIT 1) AS excerpt
 FROM conversations c JOIN conversations a ON a.bot_id=c.bot_id AND a.customer_id=c.customer_id AND a.tenant_id=c.tenant_id
 LEFT JOIN verdicts v ON v.conversation_id=a.id
 WHERE c.id=$1 AND c.bot_id=$2 AND ($3='' OR strpos(closer_lower(coalesce(v.summary,'')),closer_lower($3))>0 OR EXISTS(SELECT FROM messages m WHERE m.conversation_id=a.id AND m.sender<>'system' AND strpos(closer_lower(m.text),closer_lower($3))>0))
 ORDER BY a.last_message_at DESC,a.id LIMIT 21 OFFSET $4`, caseID(c), botID(c), query, offset)
}
