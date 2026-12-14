package support

import (
	"closerai/internal/kernel"
	"closerai/internal/platform/httpx"
	"context"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"strings"
)

func (s *Service) deskRoutes(g *gin.RouterGroup, identity func(*gin.Context) kernel.Identity, owner gin.HandlerFunc) {
	g.PUT("/orders/:ref", owner, s.putOrder)
	g.POST("/orders/:ref/access", owner, func(c *gin.Context) {
		url, err := s.createClaim(c.Request.Context(), botID(c), nil, c.Param("ref"))
		reply(c, gin.H{"url": url}, err)
	})
	g.POST("/staff/access", func(c *gin.Context) {
		id := identity(c).UserID
		url, err := s.createClaim(c.Request.Context(), botID(c), &id, "")
		reply(c, gin.H{"url": url}, err)
	})
	g.DELETE("/staff/access", func(c *gin.Context) {
		err := s.tx.Do(c.Request.Context(), func(ctx context.Context) error {
			q := s.q(ctx)
			u := identity(c).UserID
			if _, err := q.Exec(ctx, "DELETE FROM support_claims WHERE bot_id=$1 AND staff_id=$2", botID(c), u); err != nil {
				return err
			}
			_, err := q.Exec(ctx, "DELETE FROM support_staff WHERE bot_id=$1 AND user_id=$2", botID(c), u)
			return err
		})
		reply(c, gin.H{"removed": true}, err)
	})
	g.PUT("/desk", owner, func(c *gin.Context) {
		var v struct {
			Minutes int `json:"remind_minutes" binding:"min=1,max=1440"`
		}
		if !body(c, &v) {
			return
		}
		_, err := s.pool.Exec(c.Request.Context(), `INSERT INTO support_desk_settings VALUES($1,$2) ON CONFLICT(bot_id) DO UPDATE SET remind_minutes=excluded.remind_minutes`, botID(c), v.Minutes)
		reply(c, v, err)
	})
	g.GET("/queue", func(c *gin.Context) {
		rows, err := s.pool.Query(c.Request.Context(), `SELECT c.id::text AS conversation_id,h.started_at,h.due_at,h.question,h.note,h.due_at<=now() AS overdue
			FROM support_handoffs h JOIN conversations c ON c.id=h.conversation_id WHERE c.bot_id=$1 AND c.status='waiting_operator' ORDER BY h.started_at`, botID(c))
		if err != nil {
			httpx.Fail(c, err)
			return
		}
		items, err := pgx.CollectRows(rows, pgx.RowToMap)
		reply(c, items, err)
	})
	g.GET("/gaps", owner, func(c *gin.Context) {
		s.list(c, `SELECT t.id::text,t.title,count(*) AS occurrences,t.approved_answer,t.document_id::text,t.proposed,t.dismissed,t.fixed_at,u.name AS responsible,
 count(DISTINCT m.conversation_id) AS chats,max(g.created_at) AS latest,count(*) FILTER(WHERE g.created_at>t.fixed_at) AS reopened,
 (array_agg(coalesce(e.reason,'unknown') ORDER BY g.created_at DESC))[1] AS reason,
 (array_agg(g.example ORDER BY g.created_at DESC))[1:3] AS examples,(array_agg(g.id ORDER BY g.created_at DESC))[1:3] AS example_ids
 FROM support_gap_topics t JOIN support_gaps g ON g.topic_id=t.id LEFT JOIN messages m ON m.id=g.message_id
 LEFT JOIN support_episodes e ON e.question_id=m.id LEFT JOIN users u ON u.id=t.responsible
 WHERE t.bot_id=$1 AND g.created_at>=now()-make_interval(days=>$2) AND NOT g.excluded
 GROUP BY t.id,u.name ORDER BY count(*) DESC,t.title LIMIT 100`, botID(c), days(c))
	})
	g.POST("/gaps/:id/approve", owner, func(c *gin.Context) {
		id, err := uuid.Parse(c.Param("id"))
		if err != nil {
			invalid(c, "неверная тема")
			return
		}
		var v struct {
			Answer string `json:"answer" binding:"required,max=3200"`
		}
		if !body(c, &v) {
			return
		}
		answer := mask(strings.TrimSpace(v.Answer), nil)
		if answer == "" {
			invalid(c, "нужен утверждённый ответ")
			return
		}
		var document uuid.UUID
		err = s.tx.Do(c.Request.Context(), func(ctx context.Context) error {
			q := s.q(ctx)
			var title string
			var old *uuid.UUID
			var previous *string
			err := q.QueryRow(ctx, "SELECT title,document_id,approved_answer FROM support_gap_topics WHERE bot_id=$1 AND id=$2 FOR UPDATE", botID(c), id).Scan(&title, &old, &previous)
			if err != nil {
				return err
			}
			if old != nil {
				if previous == nil || *previous != answer {
					return httpx.NewError(409, "для темы уже опубликован другой ответ")
				}
				document = *old
				return nil
			}
			document, err = s.PublishFAQ(ctx, identity(c).TenantID, "FAQ · "+title, title+"\n\n"+answer)
			if err != nil {
				return err
			}
			if _, err = q.Exec(ctx, `UPDATE bot_knowledge SET documents=array_append(documents,$2::uuid) WHERE bot_id=$1`, botID(c), document); err != nil {
				return err
			}
			_, err = q.Exec(ctx, "UPDATE support_gap_topics SET document_id=$2,approved_answer=$3 WHERE id=$1", id, document, answer)
			return err
		})
		reply(c, gin.H{"document_id": document}, err)
	})
}
func (s *Service) reminderActive(ctx context.Context, key string) (bool, error) {
	var ok bool
	err := s.q(ctx).QueryRow(ctx, `SELECT EXISTS(SELECT FROM support_handoffs WHERE conversation_id::text=split_part($1,'/',1) AND extract(epoch from started_at)::text=split_part($1,'/',2))`, key).Scan(&ok)
	return ok, err
}
