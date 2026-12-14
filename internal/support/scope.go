package support

import (
	"context"

	"closerai/internal/platform/httpx"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type botScope struct {
	Dedicated *bool       `json:"dedicated" binding:"required"`
	Documents []uuid.UUID `json:"documents" binding:"max=2000"`
}

func (s *Service) scopeRoutes(g *gin.RouterGroup, owner gin.HandlerFunc) {
	g.GET("/scope", owner, func(c *gin.Context) {
		var active bool
		var docs []uuid.UUID
		err := s.pool.QueryRow(c.Request.Context(), `SELECT k.bot_id IS NOT NULL,ARRAY(SELECT d.id FROM documents d WHERE d.tenant_id=b.tenant_id AND d.revision_state='active' AND d.id=ANY(k.documents)) FROM bots b LEFT JOIN bot_knowledge k ON k.bot_id=b.id WHERE b.id=$1`, botID(c)).Scan(&active, &docs)
		reply(c, gin.H{"dedicated": active, "documents": docs}, err)
	})
	g.POST("/scope", owner, func(c *gin.Context) {
		var v botScope
		if !body(c, &v) {
			return
		}
		err := s.tx.Do(c.Request.Context(), func(ctx context.Context) error {
			q := s.q(ctx)
			var tenant uuid.UUID
			if err := q.QueryRow(ctx, "SELECT tenant_id FROM bots WHERE id=$1 FOR UPDATE", botID(c)).Scan(&tenant); err != nil {
				return err
			}
			if !*v.Dedicated {
				_, err := q.Exec(ctx, "DELETE FROM bot_knowledge WHERE bot_id=$1", botID(c))
				return err
			}
			if v.Documents == nil {
				v.Documents = []uuid.UUID{}
			}
			rows, err := q.Query(ctx, `SELECT id FROM documents WHERE tenant_id=$1 AND id=ANY($2::uuid[]) AND telegram_bot_id IS NULL AND status='ready' AND revision_state='active' ORDER BY id FOR SHARE`, tenant, v.Documents)
			if err != nil {
				return err
			}
			count := 0
			for rows.Next() {
				count++
			}
			rows.Close()
			if rows.Err() != nil {
				return rows.Err()
			}
			if count != len(v.Documents) {
				return httpx.NewError(409, "выберите только доступные действующие документы")
			}
			_, err = q.Exec(ctx, `INSERT INTO bot_knowledge(bot_id,tenant_id,documents) VALUES($1,$2,$3) ON CONFLICT(bot_id) DO UPDATE SET documents=excluded.documents`, botID(c), tenant, v.Documents)
			return err
		})
		reply(c, v, err)
	})
}
