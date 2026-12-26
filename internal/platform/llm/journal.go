package llm

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"closerai/internal/kernel"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Purpose string

const (
	Chat        Purpose = "chat"
	Verdict     Purpose = "verdict"
	Series      Purpose = "series"
	Group       Purpose = "group"
	Personal    Purpose = "personal"
	Sandbox     Purpose = "sandbox"
	Before      Purpose = "before"
	After       Purpose = "after"
	Recheck     Purpose = "recheck"
	Translation Purpose = "translation"
	Speech      Purpose = "speech"
)

type operation struct {
	tenant, bot, key uuid.UUID
	purpose          Purpose
}
type operationKey struct{}

func WithOperation(ctx context.Context, tenant, bot uuid.UUID, purpose Purpose, key any) context.Context {
	return context.WithValue(ctx, operationKey{}, operation{tenant, bot, uuid.NewSHA1(bot, []byte(fmt.Sprint(tenant, "/", purpose, "/", key))), purpose})
}

type Journal struct {
	Provider
	Pool           *pgxpool.Pool
	Vendor, Model  string
	Backup         *Journal
	Approved       func(context.Context, uuid.UUID, uuid.UUID) bool
	PrimaryTimeout time.Duration
	fallbackReason string
}

func optional(id uuid.UUID) any {
	if id == uuid.Nil {
		return nil
	}
	return id
}

func (j Journal) Chat(ctx context.Context, m []Message, o ChatOptions) (string, error) {
	op, _ := ctx.Value(operationKey{}).(operation)
	eligible := j.Backup != nil && j.Approved != nil && op.tenant != uuid.Nil && op.bot != uuid.Nil && (op.purpose == Chat || op.purpose == Series || op.purpose == Sandbox || op.purpose == "assist")
	if !eligible || !j.Approved(ctx, op.tenant, op.bot) {
		return j.single(ctx, m, o)
	}
	deadline := j.PrimaryTimeout
	if deadline <= 0 {
		deadline = 12 * time.Second
	}
	total, stop := context.WithTimeout(ctx, 2*deadline)
	defer stop()
	first, cancel := context.WithTimeout(total, deadline)
	text, err := j.single(first, m, o)
	cancel()
	if err == nil || total.Err() != nil || (!errors.Is(err, ErrTemporary) && !errors.Is(err, context.DeadlineExceeded)) {
		return text, err
	}
	if !j.Approved(total, op.tenant, op.bot) {
		return "", err
	}
	next := *j.Backup
	next.fallbackReason = "temporary"
	if errors.Is(err, context.DeadlineExceeded) {
		next.fallbackReason = "timeout"
	}
	return next.single(total, m, o)
}
func (j Journal) single(ctx context.Context, m []Message, o ChatOptions) (string, error) {
	return j.observe(ctx, o, func(opts ChatOptions) (string, error) { return j.Provider.Chat(ctx, m, opts) })
}

// Speech has no token usage contract. Record calls without guessing a cost.
func (j Journal) ObserveSpeech(ctx context.Context, model string, call func() (string, error)) (string, error) {
	j.Vendor, j.Model = "speech", model
	return j.observe(ctx, ChatOptions{}, func(ChatOptions) (string, error) { return call() })
}

// The attempt is committed independently before the network request. A crash
// leaves a pending row for reconciliation, never a reason to replay the call.
func (j Journal) observe(ctx context.Context, o ChatOptions, call func(ChatOptions) (string, error)) (string, error) {
	op, ok := ctx.Value(operationKey{}).(operation)
	if !ok {
		op = operation{purpose: "system", key: uuid.New()}
	}
	var id uuid.UUID
	err := j.Pool.QueryRow(ctx, `INSERT INTO model_attempts(tenant_id,bot_id,purpose,operation,provider,model,key_source,rate,fallback_reason)
 VALUES($1,$2,$3,$4,$5,$6,CASE $5 WHEN 'ollama' THEN 'local' WHEN 'chatapi' THEN 'platform' WHEN 'speech' THEN 'platform' WHEN 'fixture' THEN 'fixture' END,(SELECT to_jsonb(r) FROM model_rates r WHERE provider=$5 AND model=$6 AND effective<=now() ORDER BY effective DESC LIMIT 1),nullif($7,'')) RETURNING id`,
		optional(op.tenant), optional(op.bot), string(op.purpose), op.key, j.Vendor, j.Model, j.fallbackReason).Scan(&id)
	if err != nil {
		return "", fmt.Errorf("%w: journal unavailable", ErrUnavailable)
	}
	var usage *kernel.TokenUsage
	prior := o.OnUsage
	o.OnUsage = func(u kernel.TokenUsage) {
		usage = &u
		if prior != nil {
			prior(u)
		}
	}
	var external, actual string
	priorResponse := o.OnResponse
	o.OnResponse = func(request, model string) {
		external, actual = request, model
		if priorResponse != nil {
			priorResponse(request, model)
		}
	}
	started := time.Now()
	text, callErr := call(o)
	state := "ok"
	if callErr != nil {
		state = "error"
	}
	if ctx.Err() != nil {
		state = "cancelled"
	}
	var input, output, total any
	if usage != nil && usage.Prompt >= 0 && usage.Completion >= 0 && usage.Total >= 0 {
		if usage.Total > 0 {
			total = usage.Total
		}
		if usage.Prompt+usage.Completion > 0 && (usage.Total == 0 || usage.Total == usage.Prompt+usage.Completion) {
			input = usage.Prompt
			output = usage.Completion
		}
	}
	// Provider aliases may have a different price. Resolve the rate that was
	// effective at dispatch, then store a copy independent of future edits.
	save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	excluded := ""
	switch {
	case state != "ok":
		excluded = state
	case op.tenant == uuid.Nil:
		excluded = "system"
	case op.purpose == Sandbox || op.purpose == Before || op.purpose == After || op.purpose == Recheck:
		excluded = "diagnostic"
	case op.purpose == Speech:
		excluded = "unpriced_speech"
	case j.Vendor == "ollama":
		excluded = "local"
	}
	duration := time.Since(started).Milliseconds()
	for attempt := 0; attempt < 2; attempt++ {
		_, err = j.Pool.Exec(save, finishSQL, id, state, duration, input, output, total, excluded, external, actual)
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "23505" {
			excluded = "retry"
			continue
		}
		if err == nil {
			break
		}
	}
	if err != nil {
		slog.Error("model usage pending", "attempt_id", id)
	}
	return text, callErr
}

const finishSQL = `WITH prices AS (
 SELECT id,CASE WHEN $9='' OR model=$9 THEN rate ELSE (SELECT to_jsonb(r) FROM model_rates r
 WHERE r.provider=a.provider AND r.model=$9 AND effective<=a.started ORDER BY effective DESC LIMIT 1) END AS terms
 FROM model_attempts a WHERE id=$1
), amounts AS (
 SELECT id,terms,(terms->>'markup_bps')::numeric AS markup,
 CASE WHEN $4::bigint IS NOT NULL THEN ($4::numeric*(terms->>'input_million')::numeric + $5::bigint*(terms->>'output_million')::numeric)*0.000001
 WHEN terms->>'input_million'=terms->>'output_million' THEN $6::bigint*(terms->>'input_million')::numeric*0.000001 END AS subtotal FROM prices
)
UPDATE model_attempts a SET state=$2, elapsed_ms=$3,input_tokens=$4,output_tokens=$5,total_tokens=$6,rate=terms,
 cost=subtotal,estimate=CASE WHEN $7='' THEN subtotal*(1+markup*0.0001) END,
 excluded=nullif($7,''), request_id=nullif(left($8,128),''), model=coalesce(nullif(left($9,160),''),model)
 FROM amounts p WHERE a.id=p.id AND a.state='pending'`
