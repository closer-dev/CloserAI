package support

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"closerai/internal/kernel"
	"closerai/internal/platform/httpx"
	"closerai/internal/platform/llm"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
)

type PolicyAnswer struct {
	Usage     *kernel.TokenUsage `json:"usage,omitempty"`
	Reason    string             `json:"reason,omitempty"`
	Sources   []kernel.Source    `json:"sources,omitempty"`
	Text      string             `json:"text"`
	Handoff   bool               `json:"handoff"`
	Documents []uuid.UUID        `json:"documents"`
	Tokens    int                `json:"tokens"`
}
type policyJob struct {
	Run uuid.UUID `json:"run"`
	ID  uuid.UUID `json:"id"`
}

func (policyJob) Kind() string { return "support.policy_check" }

type policyWorker struct {
	river.WorkerDefaults[policyJob]
	s *Service
}

func (w *policyWorker) Timeout(*river.Job[policyJob]) time.Duration { return 3 * time.Minute }
func (w *policyWorker) Work(ctx context.Context, job *river.Job[policyJob]) (workErr error) {
	s := w.s
	var bot, tenant, draft uuid.UUID
	var question string
	var before, after []byte
	var snapshot string
	err := s.pool.QueryRow(ctx, `UPDATE support_policy_checks p SET state='running',updated_at=now()
 FROM support_policy_drafts r JOIN bots b ON b.id=r.bot_id JOIN documents d ON d.id=r.id JOIN documents base ON base.id=r.base_id
 WHERE r.id=p.draft_id AND p.id=$1 AND p.run_id=$2 AND p.state='queued' AND d.revision_state='draft' AND base.revision_state='active'
 RETURNING r.bot_id,b.tenant_id,r.id,p.question,p.before_answer,p.after_answer,p.snapshot`, job.Args.ID, job.Args.Run).Scan(&bot, &tenant, &draft, &question, &before, &after, &snapshot)

	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() {
		state := "done"
		if workErr != nil {
			state = "failed"
		}
		save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		_, err := s.pool.Exec(save, "UPDATE support_policy_checks SET state=$2,updated_at=now() WHERE id=$1 AND run_id=$3", job.Args.ID, state, job.Args.Run)
		if workErr == nil {
			workErr = err
		}
	}()
	for _, preview := range []bool{false, true} {
		if (!preview && len(before) > 0) || (preview && len(after) > 0) {
			continue
		}
		snap, e := s.snapshot(ctx, bot, draft)
		if e != nil {
			return e
		}
		if snap != snapshot {
			return errors.New("policy snapshot changed")
		}
		version := uuid.Nil
		column := "before_answer"
		if preview {
			version = draft
			column = "after_answer"
		}
		purpose := llm.Before
		if preview {
			purpose = llm.After
		}
		ans, err := s.PolicyAnswer(llm.WithOperation(ctx, tenant, bot, purpose, job.Args.Run), bot, tenant, version, question)
		if err != nil {
			return err
		}
		data, err := json.Marshal(ans)
		if err != nil {
			return err
		}
		if _, err := s.pool.Exec(ctx, "UPDATE support_policy_checks SET "+column+"=$2 WHERE id=$1 AND "+column+" IS NULL AND run_id=$3", job.Args.ID, data, job.Args.Run); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) policyRoutes(g *gin.RouterGroup, owner gin.HandlerFunc) {
	g.GET("/pages", owner, func(c *gin.Context) {
		s.list(c, `SELECT d.id::text,d.title,d.web_source,d.created_at FROM documents d JOIN bots b ON b.tenant_id=d.tenant_id WHERE b.id=$1 AND d.web_source IS NOT NULL AND d.telegram_bot_id IS NULL AND d.status='ready' AND d.revision_state='active' AND team_document_visible(b.tenant_id,b.id,d.id) ORDER BY d.created_at DESC LIMIT 100`, botID(c))
	})
	g.GET("/examples", owner, s.historyExamples)
	g.GET("/policies/:id/preview", owner, func(c *gin.Context) {
		id, err := uuid.Parse(c.Param("id"))
		if err != nil {
			invalid(c, "Выберите документ")
			return
		}
		var text string
		err = s.pool.QueryRow(c.Request.Context(), `SELECT (SELECT left(string_agg(content,E'\n' ORDER BY chunk_index),60000) FROM chunks WHERE document_id=d.id) FROM documents d JOIN bots b ON d.tenant_id=b.tenant_id WHERE d.id=$1 AND b.id=$2 AND d.telegram_bot_id IS NULL AND d.status='ready' AND d.revision_state='active' AND team_document_visible(b.tenant_id,b.id,d.id)`, id, botID(c)).Scan(&text)
		reply(c, gin.H{"text": text}, err)
	})
	g.GET("/drafts", owner, s.listDrafts)
	g.POST("/drafts/:id/restore", owner, s.restore)
	g.POST("/policies/:id/drafts", owner, s.policyDraft)
	g.GET("/drafts/:id", owner, s.policyReport)
	g.POST("/drafts/:id/check", owner, s.policyCheck)
	g.POST("/drafts/:id/publish", owner, s.policyPublish)
}
func (s *Service) policyDraft(c *gin.Context) {
	base, err := uuid.Parse(c.Param("id"))
	newPage := c.Param("id") == "new"
	if err != nil && !newPage {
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
	source := c.PostForm("web_source")
	if source != "" {
		u, err := url.Parse(source)
		if err != nil || len(source) > 512 || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			invalid(c, "Укажите HTTPS-адрес без параметров")
			return
		}
	}
	if newPage {
		if source == "" || c.PostForm("confirm") != "publish" || !strings.HasSuffix(name, ".txt") {
			invalid(c, "Подтвердите новый документ")
			return
		}
		var id uuid.UUID
		err = s.tx.Do(c.Request.Context(), func(ctx context.Context) error {
			var t uuid.UUID
			if err := s.q(ctx).QueryRow(ctx, "SELECT tenant_id FROM bots WHERE id=$1", botID(c)).Scan(&t); err != nil {
				return err
			}
			var err error
			id, err = s.UploadPolicy(ctx, t, name, name, data)
			if err != nil {
				return err
			}
			_, err = s.q(ctx).Exec(ctx, "UPDATE documents SET web_source=$1 WHERE id=$2", source, id)
			return err
		})
		reply(c, gin.H{"id": id}, err)
		return
	}
	var draft uuid.UUID
	err = s.tx.Do(c.Request.Context(), func(ctx context.Context) error {
		q := s.q(ctx)
		var tenant uuid.UUID
		var title string
		err := q.QueryRow(ctx, `SELECT b.tenant_id,d.title FROM bots b JOIN documents d ON d.tenant_id=b.tenant_id WHERE b.id=$1 AND d.id=$2 AND d.telegram_bot_id IS NULL AND team_document_visible(b.tenant_id,b.id,d.id) AND d.status='ready' AND d.revision_state='active' FOR SHARE OF d`, botID(c), base).Scan(&tenant, &title)
		if err != nil {
			return err
		}
		draft, err = s.UploadPolicy(ctx, tenant, title, name, data)
		if err != nil {
			return err
		}
		if _, err = q.Exec(ctx, "UPDATE documents SET revision_state='draft',web_source=nullif($2,'') WHERE id=$1", draft, source); err != nil {
			return err
		}
		_, err = q.Exec(ctx, "INSERT INTO support_policy_drafts(id,base_id,bot_id) VALUES($1,$2,$3)", draft, base, botID(c))
		if err != nil || c.PostForm("auto_check") == "false" {
			return err
		}
		return s.queue.Enqueue(ctx, policyPlan{Draft: draft, Bot: botID(c)}, nil)
	})
	reply(c, gin.H{"draft_id": draft}, err)
}

type policyCase struct {
	Rule     expectation `json:"expectation"`
	Question string      `json:"question" binding:"required,max=500"`
	Expected string      `json:"expected" binding:"max=240"`
}

var amountPattern = regexp.MustCompile(`(?i)(?:от|свыше|более|начиная с|не менее|при сумме)\s+([0-9]{1,3}(?:[ \x{00a0}][0-9]{3})+|[0-9]{1,8})\s*(?:₽|руб)`)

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
	err = s.scheduleChecks(c.Request.Context(), botID(c), id, v.Cases)
	reply(c, gin.H{"draft_id": id}, err)
}
func (s *Service) policyReport(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		invalid(c, "неверный черновик")
		return
	}
	var status, state string
	err = s.pool.QueryRow(c.Request.Context(), "SELECT d.status,d.revision_state FROM documents d JOIN support_policy_drafts r ON r.id=d.id WHERE d.id=$1 AND r.bot_id=$2 AND (d.revision_state<>'draft' OR team_document_visible(d.tenant_id,r.bot_id,r.base_id))", id, botID(c)).Scan(&status, &state)
	if err != nil {
		reply(c, nil, err)
		return
	}
	items, err := s.results(c.Request.Context(), botID(c), id, state != "draft")
	var text string
	var truncated bool
	if err == nil {
		err = s.pool.QueryRow(c.Request.Context(), scanRules, id).Scan(&text, &truncated)
	}
	var estimate *string
	if err == nil {
		err = s.pool.QueryRow(c.Request.Context(), `SELECT round(2*avg(sample.input_tokens*r.input_million+sample.output_tokens*r.output_million)*0.000001,6)::text
 FROM (SELECT input_tokens,output_tokens FROM model_attempts WHERE bot_id=$1 AND provider=$2 AND model=$3 AND state='ok' AND input_tokens IS NOT NULL ORDER BY started DESC LIMIT 100) sample
 CROSS JOIN (SELECT input_million,output_million FROM model_rates WHERE provider=$2 AND model=$3 AND effective<=now() ORDER BY effective DESC LIMIT 1) r`, botID(c), s.Vendor, s.Model).Scan(&estimate)
	}
	reply(c, gin.H{"estimate": estimate, "model": s.Model, "index_status": status, "state": state, "cases": items, "suggested": defaultChecks(text), "truncated": truncated}, err)
}

const scanRules = `SELECT coalesce(string_agg(content,' ' ORDER BY chunk_index),''),count(*)=128 FROM (SELECT content,chunk_index FROM chunks WHERE document_id=$1 ORDER BY chunk_index LIMIT 128) x`

func (s *Service) policyPublish(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		invalid(c, "неверный черновик")
		return
	}
	err = s.tx.Do(c.Request.Context(), func(ctx context.Context) error {
		q := s.q(ctx)
		var locked uuid.UUID
		if err := q.QueryRow(ctx, "SELECT id FROM bots WHERE id=$1 FOR UPDATE", botID(c)).Scan(&locked); err != nil {
			return err
		}
		var base uuid.UUID
		var current, draft string
		var published, ready bool
		err := q.QueryRow(ctx, `SELECT r.base_id,b.revision_state,d.revision_state,b.published,d.status='ready' AND team_document_visible(d.tenant_id,r.bot_id,b.id) FROM support_policy_drafts r JOIN documents b ON b.id=r.base_id JOIN documents d ON d.id=r.id
		WHERE r.bot_id=$1 AND r.id=$2 AND b.tenant_id=d.tenant_id FOR UPDATE OF b,d`, botID(c), id).Scan(&base, &current, &draft, &published, &ready)
		if err != nil {
			return err
		}
		if draft == "active" {
			return nil
		}
		if !ready || current != "active" || draft != "draft" {
			return httpx.NewError(409, "версия устарела")
		}
		items, err := s.results(ctx, botID(c), id, false)
		if err != nil {
			return err
		}
		for _, item := range items {
			if item.Verdict != "pass" {
				return httpx.NewError(409, "есть ошибки или неподтверждённые ответы")
			}
		}
		if len(items) == 0 {
			return httpx.NewError(409, "проверьте контрольные ответы перед публикацией")
		}
		if _, err = q.Exec(ctx, "UPDATE documents SET revision_state='retired',published=false WHERE id=$1", base); err != nil {
			return err
		}
		if _, err = q.Exec(ctx, `UPDATE bot_knowledge SET documents=array_replace(documents,$1::uuid,$2::uuid) WHERE $1=ANY(documents)`, base, id); err != nil {
			return err
		}
		if _, err = q.Exec(ctx, `UPDATE support_gap_topics SET document_id=$2 WHERE document_id=$1`, base, id); err != nil {
			return err
		}
		_, err = q.Exec(ctx, "UPDATE documents SET revision_state='active',published=$2 WHERE id=$1", id, published)
		return err
	})
	reply(c, gin.H{"published": id}, err)
}

func (s *Service) scheduleChecks(ctx context.Context, bot, id uuid.UUID, cases []policyCase) error {
	return s.tx.Do(ctx, func(ctx context.Context) error {
		q := s.q(ctx)
		var excerpt string
		var ready bool
		err := q.QueryRow(ctx, `SELECT d.status='ready' AND d.revision_state='draft' AND base.revision_state='active' AND team_document_visible(base.tenant_id,p.bot_id,base.id),coalesce((SELECT string_agg(content,' ' ORDER BY chunk_index) FROM (SELECT content,chunk_index FROM chunks WHERE document_id=d.id ORDER BY chunk_index LIMIT 128) x),'')
		FROM support_policy_drafts p JOIN documents d ON d.id=p.id JOIN documents base ON base.id=p.base_id WHERE p.bot_id=$1 AND p.id=$2 FOR UPDATE OF d`, bot, id).Scan(&ready, &excerpt)
		if err != nil {
			return err
		}
		if !ready {
			return httpx.NewError(409, "нужен готовый черновик действующего регламента")
		}
		if len(cases) == 0 {
			cases = defaultChecks(excerpt)
		}
		snap, err := s.snapshot(ctx, bot, id)
		if err != nil {
			return err
		}
		for _, v := range cases {
			question := strings.TrimSpace(v.Question)
			if question == "" {
				return httpx.NewError(400, "нужен вопрос")
			}
			var check, run uuid.UUID
			rule, err := json.Marshal(v.Rule)
			if err != nil {
				return err
			}
			var state string
			err = q.QueryRow(ctx, `INSERT INTO support_policy_checks AS c(draft_id,question,expected,expectation,snapshot)
 VALUES($1,$2,$3,$4,$5) ON CONFLICT(draft_id,question) DO UPDATE SET
 expected=excluded.expected,expectation=excluded.expectation,reviewed_by=NULL,reviewed_at=NULL,
 state=CASE WHEN c.snapshot=$5 AND c.state='done' THEN 'done' ELSE 'queued' END,
 before_answer=CASE WHEN c.snapshot=$5 THEN c.before_answer END,
 after_answer=CASE WHEN c.snapshot=$5 THEN c.after_answer END,
 updated_at=now(),run_id=gen_random_uuid(),snapshot=$5
 WHERE c.snapshot IS DISTINCT FROM $5 OR c.state='failed' OR
 (c.state IN ('running','queued') AND c.updated_at<now()-interval '10 minutes') OR
 (c.state='done' AND (c.expected<>excluded.expected OR c.expectation<>excluded.expectation))
 RETURNING id,run_id,state`, id, question, strings.TrimSpace(v.Expected), rule, snap).Scan(&check, &run, &state)
			if errors.Is(err, pgx.ErrNoRows) {
				var same bool
				if e := q.QueryRow(ctx, "SELECT expected=$3 AND expectation=$4 FROM support_policy_checks WHERE draft_id=$1 AND question=$2", id, question, strings.TrimSpace(v.Expected), rule).Scan(&same); e != nil {
					return e
				}
				if !same {
					return httpx.NewError(409, "проверка выполняется, повторите после завершения")
				}
				continue
			}
			if err != nil {
				return err
			}
			if state == "done" {
				continue
			}
			if err := s.queue.Enqueue(ctx, policyJob{ID: check, Run: run}, &river.InsertOpts{MaxAttempts: 1, UniqueOpts: river.UniqueOpts{ByArgs: true}}); err != nil {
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
}

type policyPlan struct {
	Draft uuid.UUID `json:"draft"`
	Bot   uuid.UUID `json:"bot"`
}

func (policyPlan) Kind() string { return "support.plan_policy_checks" }

type planWorker struct {
	river.WorkerDefaults[policyPlan]
	s *Service
}

func (w *planWorker) Work(ctx context.Context, j *river.Job[policyPlan]) error {
	var state, revision string
	err := w.s.pool.QueryRow(ctx, "SELECT d.status,d.revision_state FROM documents d JOIN support_policy_drafts p ON p.id=d.id WHERE d.id=$1 AND p.bot_id=$2", j.Args.Draft, j.Args.Bot).Scan(&state, &revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if revision != "draft" || state == "failed" {
		return nil
	}
	if state != "ready" {
		return river.JobSnooze(2 * time.Second)
	}
	return w.s.scheduleChecks(ctx, j.Args.Bot, j.Args.Draft, nil)
}

func (s *Service) historyExamples(c *gin.Context) {
	rows, err := s.pool.Query(c.Request.Context(), `SELECT left(m.text,500),coalesce(u.first_name,''),coalesce(u.last_name,''),coalesce(u.username,'') FROM support_episodes e JOIN messages m ON m.id=e.question_id JOIN conversations c ON m.conversation_id=c.id JOIN customers u ON u.id=c.customer_id WHERE e.bot_id=$1 AND c.bot_id=e.bot_id AND e.opened>now()-interval '7 days' AND m.sender='customer' AND left(m.text,1)<>'/' ORDER BY e.opened DESC LIMIT 200`, botID(c))
	if err != nil {
		reply(c, nil, err)
		return
	}
	defer rows.Close()
	seen := map[string]bool{}
	questions := []string{}
	for rows.Next() {
		var text, a, b, d string
		if err := rows.Scan(&text, &a, &b, &d); err != nil {
			reply(c, nil, err)
			return
		}
		text = mask(text, []string{a, b, d})
		if !seen[text] && text != "[…]" && len(questions) < 30 {
			seen[text] = true
			questions = append(questions, text)
		}
	}
	reply(c, questions, rows.Err())
}
