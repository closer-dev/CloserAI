package support

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"closerai/internal/kernel"
	"closerai/internal/platform/httpx"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type expectation struct {
	Mode       string     `json:"mode" binding:"omitempty,oneof=answer handoff manual"`
	Amount     string     `json:"amount" binding:"omitempty,numeric,max=9"`
	Unit       string     `json:"unit" binding:"max=48"`
	Comparison string     `json:"comparison" binding:"max=24"`
	Start      string     `json:"start" binding:"max=100"`
	Forbidden  string     `json:"forbidden" binding:"max=180"`
	Source     *uuid.UUID `json:"source"`
}
type checkResult struct {
	ID         uuid.UUID     `json:"id"`
	Question   string        `json:"question"`
	Expected   string        `json:"expected"`
	Rule       expectation   `json:"expectation"`
	State      string        `json:"state"`
	Before     *PolicyAnswer `json:"before_answer"`
	After      *PolicyAnswer `json:"after_answer"`
	ReviewedBy *uuid.UUID    `json:"reviewed_by"`
	ReviewedAt *time.Time    `json:"reviewed_at"`
	Run        uuid.UUID     `json:"run_id"`
	Snapshot   *string       `json:"-"`
	Changed    bool          `json:"changed" db:"-"`
	Match      *bool         `json:"matches_expected" db:"-"`
	Verdict    string        `json:"verdict" db:"-"`
}

func evaluate(c checkResult) string {
	if c.State == "failed" {
		return "failed"
	}
	if c.State != "done" || c.Before == nil || c.After == nil || strings.TrimSpace(c.After.Text) == "" {
		return "pending"
	}
	a, r := c.After, c.Rule
	if a.Reason == "invalid_citation" || a.Reason == "fact_conflict" || a.Reason == "context_limit" {
		return "error"
	}
	if r.Mode == "handoff" {
		if !a.Handoff {
			return "error"
		}
		return "pass"
	}
	if a.Handoff && (r.Mode == "answer" || c.Expected != "" || r.Amount != "") {
		return "error"
	}
	if r.Source != nil && !slices.ContainsFunc(a.Sources, func(s kernel.Source) bool { return s.DocumentID == *r.Source }) {
		return "error"
	}
	if r.Forbidden != "" && kernel.ConditionMatch(a.Text, r.Forbidden) {
		return "error"
	}
	if r.Amount != "" {
		term := strings.TrimSpace(fmt.Sprint(r.Comparison, " ", r.Amount, " ", r.Unit))
		if r.Unit == "" || !kernel.ConditionMatch(a.Text, term) {
			return "error"
		}
	}
	if r.Start != "" && !kernel.ConditionMatch(a.Text, r.Start) {
		return "error"
	}
	if c.Expected != "" && !kernel.ConditionMatch(a.Text, c.Expected) {
		return "error"
	}
	// A pickup clause can satisfy a courier expectation by accident.
	ambiguous := strings.Contains(kernel.ConditionText(a.Text), "самовывоз") && (strings.Contains(kernel.ConditionText(c.Question), "достав") || strings.Contains(kernel.ConditionText(c.Question), "курьер"))
	if !ambiguous && r.Mode != "manual" && !a.Handoff && (r.Amount != "" || kernel.ConditionText(c.Expected) == "бесплатна") {
		return "pass"
	}
	if c.ReviewedAt != nil && c.ReviewedBy != nil {
		return "pass"
	}
	return "manual"
}

// A single company knowledge base is shared by all bots. Snapshot every
// eligible revision, plus the preview and generation settings.
func (s *Service) snapshot(ctx context.Context, bot, id uuid.UUID) (string, error) {
	var value string
	err := s.q(ctx).QueryRow(ctx, `SELECT md5(concat_ws('|',$3::text,b.system_prompt,b.handoff_threshold,p.id,p.base_id,(SELECT documents::text FROM bot_knowledge WHERE bot_id=b.id),
 (SELECT string_agg(concat_ws('/',d.id,d.embed_model,d.revision_state,d.status,d.updated_at AT TIME ZONE 'UTC'),',' ORDER BY d.id)
 FROM documents d WHERE d.tenant_id=b.tenant_id AND d.telegram_bot_id IS NULL AND (d.revision_state='active' OR d.id=p.id))))
 FROM support_policy_drafts p JOIN bots b ON b.id=p.bot_id WHERE p.bot_id=$1 AND p.id=$2`, bot, id, s.Profile).Scan(&value)
	return value, err
}
func (s *Service) results(ctx context.Context, bot, id uuid.UUID, archived bool) ([]checkResult, error) {
	snap, err := s.snapshot(ctx, bot, id)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).Query(ctx, `SELECT id,question,expected,expectation,
 CASE WHEN state IN ('queued','running') AND updated_at<now()-interval '10 minutes' THEN 'failed' ELSE state END AS state,before_answer,after_answer,reviewed_by,reviewed_at,run_id,snapshot FROM support_policy_checks WHERE draft_id=$1 ORDER BY question`, id)
	if err != nil {
		return nil, err
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[checkResult])
	if err != nil {
		return nil, err
	}
	for i := range items {
		c := &items[i]
		c.Verdict = evaluate(*c)
		if !archived && (c.Snapshot == nil || *c.Snapshot != snap) {
			c.Verdict = "stale"
		}
		if c.Before != nil && c.After != nil {
			c.Changed = c.Before.Text != c.After.Text
		}
		if c.Expected != "" && c.After != nil {
			v := kernel.ConditionMatch(c.After.Text, c.Expected)
			c.Match = &v
		}
	}
	return items, nil
}

func (s *Service) review(ctx context.Context, bot, id, check, run, actor uuid.UUID) error {
	return s.tx.Do(ctx, func(ctx context.Context) error {
		var locked uuid.UUID
		if err := s.q(ctx).QueryRow(ctx, `SELECT p.id FROM support_policy_drafts p JOIN documents d ON d.id=p.id WHERE p.bot_id=$1 AND p.id=$2 AND d.revision_state='draft' FOR UPDATE OF d`, bot, id).Scan(&locked); err != nil {
			return err
		}
		items, err := s.results(ctx, bot, id, false)
		if err != nil {
			return err
		}
		for _, c := range items {
			if c.ID == check && c.Run == run && c.Verdict == "manual" {
				_, err = s.q(ctx).Exec(ctx, "UPDATE support_policy_checks SET reviewed_by=$2,reviewed_at=now() WHERE id=$1", check, actor)
				return err
			}
		}
		return httpx.NewError(409, "обновите проверку перед подтверждением")
	})
}
