package support

import (
	"context"
	"errors"
	"strings"

	"closerai/internal/kernel"
	"closerai/internal/platform/httpx"
	"closerai/internal/platform/llm"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func (s *Service) qualityRoutes(g *gin.RouterGroup, identity func(*gin.Context) kernel.Identity, owner gin.HandlerFunc) {
	g.POST("/reviews", func(c *gin.Context) {
		var v struct {
			Conversation uuid.UUID `json:"conversation"`
			Message      int64     `json:"message" binding:"required"`
			Category     string    `json:"category" binding:"oneof=fact condition missing extra needed other"`
			Note         string    `json:"note" binding:"max=500"`
			Suggestion   string    `json:"suggestion" binding:"max=1000"`
		}
		if !body(c, &v) {
			return
		}
		u := identity(c)
		var id int64
		err := s.pool.QueryRow(c.Request.Context(), `INSERT INTO support_reviews AS r(message_id,author,category,note,suggestion)
 SELECT m.id,$1,$2,$3,$4 FROM messages m JOIN conversations c ON c.id=m.conversation_id
 WHERE c.id=$5 AND c.bot_id=$6 AND c.tenant_id=$7 AND m.id=$8 AND m.sender='bot'
 ON CONFLICT(message_id,author) DO UPDATE SET category=r.category RETURNING message_id`, u.UserID, v.Category, mask(v.Note, nil), mask(v.Suggestion, nil), v.Conversation, botID(c), u.TenantID, v.Message).Scan(&id)
		reply(c, gin.H{"message": id}, err)
	})
	g.GET("/reviews", owner, s.reviews)
	g.GET("/controls", owner, func(c *gin.Context) {
		s.list(c, `SELECT k.id::text,k.topic_id::text,k.message_id,k.question,k.expected,r.id::text AS run_id,r.reviewed_at,
 CASE WHEN r.expected=k.expected THEN jsonb_set(r.answer,'{sources}',coalesce((SELECT jsonb_agg(src) FROM jsonb_array_elements(r.answer->'sources') src
 JOIN documents d ON d.id=(src->>'document_id')::uuid JOIN bots b ON b.tenant_id=d.tenant_id AND b.id=k.bot_id
 WHERE d.telegram_bot_id IS NULL AND team_document_visible(d.tenant_id,b.id,d.id)),'[]')) END AS answer,
 CASE WHEN r.expected=k.expected THEN r.passed END AS passed,r.created_at,
 (SELECT count(*) FROM support_rechecks x WHERE x.control_id=k.id) AS runs
 FROM support_controls k LEFT JOIN LATERAL (SELECT * FROM support_rechecks WHERE control_id=k.id ORDER BY created_at DESC LIMIT 1) r ON true
 WHERE k.bot_id=$1 ORDER BY k.question LIMIT 100`, botID(c))
	})
	g.POST("/controls", owner, s.saveControl)
	g.POST("/controls/:id/verify", owner, func(c *gin.Context) {
		var v struct {
			Run uuid.UUID `json:"run_id" binding:"required"`
		}
		if !body(c, &v) {
			return
		}
		id, err := uuid.Parse(c.Param("id"))
		if err != nil {
			invalid(c, "неверный вопрос")
			return
		}
		var accepted uuid.UUID
		err = s.pool.QueryRow(c.Request.Context(), `WITH ok AS (
 UPDATE support_rechecks r SET reviewed_by=coalesce(r.reviewed_by,$4),reviewed_at=coalesce(r.reviewed_at,now())
 FROM support_controls k WHERE k.id=$1 AND k.bot_id=$2 AND k.expected=r.expected AND r.passed AND r.id=$3 AND r.control_id=k.id
 AND r.id=(SELECT id FROM support_rechecks WHERE control_id=k.id ORDER BY created_at DESC LIMIT 1)
 AND EXISTS(SELECT FROM jsonb_array_elements(r.answer->'sources') src JOIN documents d ON d.id=(src->>'document_id')::uuid
 JOIN bots b ON b.id=k.bot_id AND d.tenant_id=b.tenant_id WHERE d.revision_state='active' AND team_document_visible(d.tenant_id,b.id,d.id))
 RETURNING k.topic_id,r.id,r.reviewed_at
 ), fixed AS (UPDATE support_gap_topics t SET fixed_at=ok.reviewed_at,dismissed=NULL FROM ok WHERE t.id=ok.topic_id RETURNING t.id)
 SELECT id FROM ok`, id, botID(c), v.Run, identity(c).UserID).Scan(&accepted)
		if errors.Is(err, pgx.ErrNoRows) {
			err = httpx.NewError(409, "повторите проверку на действующей версии")
		}
		reply(c, gin.H{"accepted": accepted}, err)
	})
	g.POST("/controls/:id/recheck", owner, func(c *gin.Context) { s.recheck(c, identity(c)) })
	g.POST("/gaps/:id/edit", owner, func(c *gin.Context) {
		var v struct {
			Proposed  string `json:"proposed" binding:"max=3200"`
			Dismissed string `json:"dismissed" binding:"max=250"`
			Exclude   int64  `json:"exclude"`
		}
		if !body(c, &v) {
			return
		}
		id, err := uuid.Parse(c.Param("id"))
		if err != nil {
			invalid(c, "неверная тема")
			return
		}
		var result uuid.UUID
		if v.Exclude != 0 {
			err = s.pool.QueryRow(c.Request.Context(), "UPDATE support_gaps SET excluded=true WHERE bot_id=$1 AND topic_id=$2 AND id=$3 RETURNING topic_id", botID(c), id, v.Exclude).Scan(&result)
		} else {
			err = s.pool.QueryRow(c.Request.Context(), `UPDATE support_gap_topics SET proposed=nullif($3,''),dismissed=nullif($4,''),responsible=$5
 WHERE bot_id=$1 AND id=$2 RETURNING id`, botID(c), id, mask(strings.TrimSpace(v.Proposed), nil), mask(strings.TrimSpace(v.Dismissed), nil), identity(c).UserID).Scan(&result)
		}
		reply(c, gin.H{"id": result}, err)
	})
}

func (s *Service) reviews(c *gin.Context) {
	rows, err := s.pool.Query(c.Request.Context(), `WITH recent AS (
 SELECT r.message_id,count(*) AS votes,max(r.created_at) AS latest,
 jsonb_agg(jsonb_build_object('category',r.category,'note',r.note,'suggestion',r.suggestion)) AS ratings
 FROM support_reviews r JOIN messages m ON m.id=r.message_id JOIN conversations c ON c.id=m.conversation_id
 WHERE c.bot_id=$1 AND r.created_at >= now()-make_interval(days=>$2) GROUP BY r.message_id ORDER BY latest DESC LIMIT 100)
 SELECT r.*,q.text AS question,m.text AS answer,e.reason,e.topic,
 ARRAY[u.first_name,u.last_name,u.username] AS names,
 (SELECT jsonb_agg(CASE WHEN d.id IS NULL THEN jsonb_build_object('title','Версия недоступна') ELSE src END ORDER BY ord)
 FROM jsonb_array_elements(nullif(m.sources,'null'::jsonb)) WITH ORDINALITY x(src,ord) LEFT JOIN documents d ON d.id=(src->>'document_id')::uuid AND d.tenant_id=c.tenant_id AND d.telegram_bot_id IS NULL AND team_document_visible(c.tenant_id,c.bot_id,d.id)) AS sources
 FROM recent r JOIN messages m ON m.id=r.message_id JOIN conversations c ON c.id=m.conversation_id JOIN customers u ON u.id=c.customer_id
 LEFT JOIN support_episodes e ON e.answer_id=m.id
 LEFT JOIN LATERAL (SELECT text FROM messages WHERE conversation_id=c.id AND sender='customer' AND id<m.id AND (e.question_id IS NULL OR id=e.question_id) ORDER BY id DESC LIMIT 1) q ON true
 ORDER BY latest DESC`, botID(c), days(c))
	if err != nil {
		reply(c, nil, err)
		return
	}
	items, err := pgx.CollectRows(rows, pgx.RowToMap)
	for _, item := range items {
		var names []string
		if a, ok := item["names"].([]any); ok {
			for _, n := range a {
				if name, ok := n.(string); ok {
					names = append(names, name)
				}
			}
		}
		delete(item, "names")
		if ratings, ok := item["ratings"].([]any); ok {
			for _, rating := range ratings {
				if m, ok := rating.(map[string]any); ok {
					for _, k := range []string{"note", "suggestion"} {
						if v, ok := m[k].(string); ok {
							m[k] = mask(v, names)
						}
					}
				}
			}
		}
		for _, k := range []string{"question", "answer"} {
			if str, ok := item[k].(string); ok {
				item[k] = mask(str, names)
			}
		}
	}
	reply(c, items, err)
}
func (s *Service) saveControl(c *gin.Context) {
	var v struct {
		Topic    *uuid.UUID `json:"topic_id"`
		Message  *int64     `json:"message_id"`
		Question string     `json:"question" binding:"required,max=500"`
		Expected string     `json:"expected" binding:"required,max=240"`
	}
	if !body(c, &v) {
		return
	}
	question, expected := mask(strings.TrimSpace(v.Question), nil), mask(strings.TrimSpace(v.Expected), nil)
	if question == "" || expected == "" {
		invalid(c, "укажите вопрос и условие")
		return
	}
	var id uuid.UUID
	err := s.pool.QueryRow(c.Request.Context(), `INSERT INTO support_controls AS k(bot_id,question,expected,topic_id,message_id)
 SELECT $1,$2,$3,$4,$5 WHERE ($4::uuid IS NULL OR EXISTS(SELECT FROM support_gap_topics WHERE id=$4 AND bot_id=$1))
 AND ($5::bigint IS NULL OR EXISTS(SELECT FROM messages m JOIN conversations c ON c.id=m.conversation_id WHERE c.bot_id=$1 AND m.id=$5 AND m.sender='bot'))
 ON CONFLICT(bot_id,question) DO UPDATE SET expected=excluded.expected,topic_id=coalesce(excluded.topic_id,k.topic_id),message_id=coalesce(excluded.message_id,k.message_id)
 RETURNING id`, botID(c), question, expected, v.Topic, v.Message).Scan(&id)
	reply(c, gin.H{"id": id}, err)
}
func (s *Service) recheck(c *gin.Context, u kernel.Identity) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		invalid(c, "неверный вопрос")
		return
	}
	ctx := c.Request.Context()
	var question, expected string
	err = s.pool.QueryRow(ctx, "SELECT question,expected FROM support_controls WHERE bot_id=$1 AND id=$2", botID(c), id).Scan(&question, &expected)
	if err != nil {
		reply(c, nil, err)
		return
	}
	ans, err := s.PolicyAnswer(llm.WithOperation(ctx, u.TenantID, botID(c), llm.Recheck, uuid.New()), botID(c), u.TenantID, uuid.Nil, question)
	if err != nil {
		reply(c, nil, httpx.NewError(503, "проверка временно недоступна"))
		return
	}
	pass := !ans.Handoff && len(ans.Sources) > 0 && kernel.ConditionMatch(ans.Text, expected)
	err = s.tx.Do(ctx, func(ctx context.Context) error {
		q := s.q(ctx)
		var topic *uuid.UUID
		err := q.QueryRow(ctx, "SELECT topic_id FROM support_controls WHERE id=$1 AND expected=$2 AND bot_id=$3 FOR UPDATE", id, expected, botID(c)).Scan(&topic)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NewError(409, "условие изменилось")
		}
		if err != nil {
			return err
		}
		_, err = q.Exec(ctx, "INSERT INTO support_rechecks(control_id,answer,passed,expected) VALUES($1,$2,$3,$4)", id, ans, pass, expected)
		if err != nil || topic == nil || pass {
			return err
		}
		_, err = q.Exec(ctx, "UPDATE support_gap_topics SET fixed_at=NULL WHERE id=$1 AND bot_id=$2", topic, botID(c))
		return err
	})
	reply(c, gin.H{"passed": pass, "answer": ans}, err)
}
