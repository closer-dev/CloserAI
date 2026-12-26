package support

import (
	"context"

	"closerai/internal/platform/httpx"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func (s *Service) list(c *gin.Context, sql string, args ...any) {
	rows, err := s.pool.Query(c.Request.Context(), sql, args...)
	if err != nil {
		reply(c, nil, err)
		return
	}
	items, err := pgx.CollectRows(rows, pgx.RowToMap)
	reply(c, items, err)
}
func (s *Service) listDrafts(c *gin.Context) {
	s.list(c, `SELECT d.id::text,d.filename,d.title,d.status,d.error,d.index_retryable,d.revision_state AS state,
 d.web_source,base.id::text AS base_id,base.filename AS original,base.published OR d.published AS published,base.revision_state AS base_state,d.created_at
 FROM support_policy_drafts p JOIN documents d ON d.id=p.id JOIN documents base ON base.id=p.base_id
 WHERE p.bot_id=$1 ORDER BY d.created_at DESC LIMIT 100`, botID(c))
}

func (s *Service) restore(c *gin.Context) {
	id, e := uuid.Parse(c.Param("id"))
	if e != nil {
		invalid(c, "неверная версия")
		return
	}
	var draft uuid.UUID
	err := s.tx.Do(c.Request.Context(), func(ctx context.Context) error {
		q := s.q(ctx)
		var t uuid.UUID
		var title, name string
		var data []byte
		err := q.QueryRow(ctx, `SELECT b.tenant_id,b.title,b.filename,b.original FROM support_policy_drafts p
 JOIN documents d ON d.id=p.id JOIN documents b ON b.id=p.base_id AND b.tenant_id=d.tenant_id JOIN bots a ON a.id=p.bot_id AND a.tenant_id=d.tenant_id
 WHERE p.id=$1 AND p.bot_id=$2 AND d.revision_state='active' AND b.revision_state='retired' AND b.telegram_bot_id IS NULL AND team_document_visible(d.tenant_id,p.bot_id,d.id) FOR SHARE OF d,b`, id, botID(c)).Scan(&t, &title, &name, &data)
		if err != nil {
			return err
		}
		if len(data) == 0 {
			return httpx.NewError(409, "версия недоступна")
		}
		draft, err = s.UploadPolicy(ctx, t, title, name, data)
		if err != nil {
			return err
		}
		if _, err = q.Exec(ctx, "UPDATE documents SET revision_state='draft',web_source=(SELECT b.web_source FROM support_policy_drafts p JOIN documents b ON b.id=p.base_id WHERE p.id=$2) WHERE id=$1", draft, id); err != nil {
			return err
		}
		_, err = q.Exec(ctx, "INSERT INTO support_policy_drafts(id,base_id,bot_id) VALUES($1,$2,$3)", draft, id, botID(c))
		return err
	})
	reply(c, gin.H{"draft_id": draft}, err)
}
