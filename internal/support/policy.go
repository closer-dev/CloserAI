package support

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"closerai/internal/platform/httpx"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
)

type PolicyAnswer struct {
	Text      string      `json:"text"`
	Handoff   bool        `json:"handoff"`
	Documents []uuid.UUID `json:"documents"`
	Tokens    int         `json:"tokens"`
}
type policyJob struct {
	ID uuid.UUID `json:"id"`
}

func (policyJob) Kind() string { return "support.policy_check" }

type policyWorker struct {
	river.WorkerDefaults[policyJob]
	s *Service
}

func (w *policyWorker) Timeout(*river.Job[policyJob]) time.Duration { return 3 * time.Minute }
func (w *policyWorker) Work(ctx context.Context, job *river.Job[policyJob]) error {
	s := w.s
	var bot, tenant, draft uuid.UUID
	var question string
	var before, after []byte
	err := s.pool.QueryRow(ctx, `SELECT r.bot_id,b.tenant_id,r.id,p.question,p.before_answer,p.after_answer FROM support_policy_checks p
	JOIN support_policy_drafts r ON r.id=p.draft_id JOIN bots b ON b.id=r.bot_id JOIN documents d ON d.id=r.id WHERE p.id=$1 AND d.revision_state='draft'`, job.Args.ID).Scan(&bot, &tenant, &draft, &question, &before, &after)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, preview := range []bool{false, true} {
		if (!preview && len(before) > 0) || (preview && len(after) > 0) {
			continue
		}
		version := uuid.Nil
		column := "before_answer"
		if preview {
			version = draft
			column = "after_answer"
		}
		ans, err := s.PolicyAnswer(ctx, bot, tenant, version, question)
		if err != nil {
			return err
		}
		data, err := json.Marshal(ans)
		if err != nil {
			return err
		}
		if _, err := s.pool.Exec(ctx, "UPDATE support_policy_checks SET "+column+"=$2 WHERE id=$1 AND "+column+" IS NULL", job.Args.ID, data); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) policyRoutes(g *gin.RouterGroup, owner gin.HandlerFunc) {
	g.POST("/policies/:id/drafts", owner, s.policyDraft)
	g.GET("/drafts/:id", owner, s.policyReport)
	g.POST("/drafts/:id/check", owner, s.policyCheck)
	g.POST("/drafts/:id/publish", owner, s.policyPublish)
}
func (s *Service) policyDraft(c *gin.Context) {
	base, err := uuid.Parse(c.Param("id"))
	if err != nil {
		invalid(c, "неверный документ")
		return
	}
	const limit = 10 << 20
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit+(64<<10))
	defer func() {
		if f := c.Request.MultipartForm; f != nil {
			_ = f.RemoveAll()
		}
	}()
	file, h, err := c.Request.FormFile("file")
	if err != nil {
		invalid(c, "прикрепите файл регламента")
		return
	}
	defer file.Close()
	name := filepath.Base(h.Filename)
	switch strings.ToLower(filepath.Ext(name)) {
	case ".pdf", ".txt", ".md", ".docx":
	default:
		invalid(c, "поддерживаются PDF, TXT, MD и DOCX")
		return
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || len(data) == 0 || len(data) > limit {
		invalid(c, "файл должен содержать от 1 байта до 10 МБ")
		return
	}
	var draft uuid.UUID
	err = s.tx.Do(c.Request.Context(), func(ctx context.Context) error {
		q := s.q(ctx)
		var tenant uuid.UUID
		var title string
		err := q.QueryRow(ctx, `SELECT b.tenant_id,d.title FROM bots b JOIN documents d ON d.tenant_id=b.tenant_id WHERE b.id=$1 AND d.id=$2 AND d.telegram_bot_id IS NULL AND d.status='ready' AND d.revision_state='active' FOR SHARE OF d`, botID(c), base).Scan(&tenant, &title)
		if err != nil {
			return err
		}
		draft, err = s.UploadPolicy(ctx, tenant, title, name, data)
		if err != nil {
			return err
		}
		if _, err = q.Exec(ctx, "UPDATE documents SET revision_state='draft' WHERE id=$1", draft); err != nil {
			return err
		}
		_, err = q.Exec(ctx, "INSERT INTO support_policy_drafts VALUES($1,$2,$3)", draft, base, botID(c))
		return err
	})
	reply(c, gin.H{"draft_id": draft}, err)
}

type policyCase struct {
	Question string `json:"question" binding:"required,max=500"`
	Expected string `json:"expected" binding:"max=240"`
}

var amountPattern = regexp.MustCompile(`(?i)([0-9]{1,3}(?:[ \x{00a0}][0-9]{3})+|[0-9]{1,8})\s*(?:₽|руб)`)

func defaultChecks(text string) []policyCase {
	out := []policyCase{{Question: "Какие условия действуют согласно этому регламенту?"}}
	if m := amountPattern.FindStringSubmatch(text); m != nil {
		x, _ := strconv.Atoi(strings.NewReplacer(" ", "", "\u00a0", "").Replace(m[1]))
		for _, n := range []int{x - 1, x, x + 1} {
			if n >= 0 {
				out = append(out, policyCase{Question: fmt.Sprintf("Какие условия действуют при сумме заказа %d рублей?", n)})
			}
		}
	}
	return out
}
func (s *Service) policyCheck(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		invalid(c, "неверный черновик")
		return
	}
	var v struct {
		Cases []policyCase `json:"cases" binding:"max=10,dive"`
	}
	if !body(c, &v) {
		return
	}
	err = s.tx.Do(c.Request.Context(), func(ctx context.Context) error {
		q := s.q(ctx)
		var excerpt string
		var ready bool
		err := q.QueryRow(ctx, `SELECT d.status='ready' AND d.revision_state='draft' AND base.revision_state='active',coalesce((SELECT string_agg(content,' ' ORDER BY chunk_index) FROM (SELECT content,chunk_index FROM chunks WHERE document_id=d.id ORDER BY chunk_index LIMIT 4) x),'')
		FROM support_policy_drafts p JOIN documents d ON d.id=p.id JOIN documents base ON base.id=p.base_id WHERE p.bot_id=$1 AND p.id=$2 FOR UPDATE OF d`, botID(c), id).Scan(&ready, &excerpt)
		if err != nil {
			return err
		}
		if !ready {
			return httpx.NewError(409, "нужен готовый черновик действующего регламента")
		}
		if len(v.Cases) == 0 {
			v.Cases = defaultChecks(excerpt)
		}
		for _, v := range v.Cases {
			question := strings.TrimSpace(v.Question)
			if question == "" {
				return httpx.NewError(400, "нужен вопрос")
			}
			var check uuid.UUID
			err := q.QueryRow(ctx, `INSERT INTO support_policy_checks(draft_id,question,expected) VALUES($1,$2,$3) ON CONFLICT(draft_id,question) DO NOTHING RETURNING id`, id, question, strings.TrimSpace(v.Expected)).Scan(&check)
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			if err := s.queue.Enqueue(ctx, policyJob{check}, &river.InsertOpts{MaxAttempts: 2}); err != nil {
				return err
			}
		}
		var count int
		if err = q.QueryRow(ctx, "SELECT count(*) FROM support_policy_checks WHERE draft_id=$1", id).Scan(&count); err != nil {
			return err
		}
		if count > 10 {
			return httpx.NewError(400, "не более 10 контрольных вопросов на версию")
		}
		return nil
	})
	reply(c, gin.H{"draft_id": id}, err)
}
func (s *Service) policyReport(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		invalid(c, "неверный черновик")
		return
	}
	var status, state string
	err = s.pool.QueryRow(c.Request.Context(), "SELECT d.status,d.revision_state FROM documents d JOIN support_policy_drafts r ON r.id=d.id WHERE d.id=$1 AND r.bot_id=$2", id, botID(c)).Scan(&status, &state)
	if err != nil {
		reply(c, nil, err)
		return
	}
	rows, err := s.pool.Query(c.Request.Context(), `SELECT question,expected,before_answer,after_answer,
	before_answer->>'text' IS DISTINCT FROM after_answer->>'text' AS changed,
	CASE WHEN expected<>'' AND after_answer IS NOT NULL THEN position(lower(expected) in lower(after_answer->>'text'))>0 END AS matches_expected
	FROM support_policy_checks WHERE draft_id=$1 ORDER BY question`, id)
	if err != nil {
		reply(c, nil, err)
		return
	}
	items, err := pgx.CollectRows(rows, pgx.RowToMap)
	reply(c, gin.H{"index_status": status, "state": state, "cases": items}, err)
}
func (s *Service) policyPublish(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		invalid(c, "неверный черновик")
		return
	}
	err = s.tx.Do(c.Request.Context(), func(ctx context.Context) error {
		q := s.q(ctx)
		var base uuid.UUID
		var current, draft string
		var published bool
		err := q.QueryRow(ctx, `SELECT r.base_id,b.revision_state,d.revision_state,b.published FROM support_policy_drafts r JOIN documents b ON b.id=r.base_id JOIN documents d ON d.id=r.id
		WHERE r.bot_id=$1 AND r.id=$2 FOR UPDATE OF b,d`, botID(c), id).Scan(&base, &current, &draft, &published)
		if err != nil {
			return err
		}
		if draft == "active" {
			return nil
		}
		if current != "active" || draft != "draft" {
			return httpx.NewError(409, "версия устарела")
		}
		var n, bad int
		err = q.QueryRow(ctx, `SELECT count(*),count(*) FILTER(WHERE before_answer IS NULL OR after_answer IS NULL OR (expected<>'' AND position(lower(expected) in lower(after_answer->>'text'))=0)) FROM support_policy_checks WHERE draft_id=$1`, id).Scan(&n, &bad)
		if err != nil {
			return err
		}
		if n == 0 || bad != 0 {
			return httpx.NewError(409, "проверьте контрольные ответы перед публикацией")
		}
		if _, err = q.Exec(ctx, "UPDATE documents SET revision_state='retired',published=false WHERE id=$1", base); err != nil {
			return err
		}
		_, err = q.Exec(ctx, "UPDATE documents SET revision_state='active',published=$2 WHERE id=$1", id, published)
		return err
	})
	reply(c, gin.H{"published": id}, err)
}
