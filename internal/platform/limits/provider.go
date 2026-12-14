package limits

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"closerai/internal/kernel"
	"closerai/internal/platform/llm"
	"github.com/google/uuid"
)

type Provider struct {
	llm.Provider
	Store *Store
}

func (p Provider) Chat(ctx context.Context, msgs []llm.Message, opts llm.ChatOptions) (string, error) {
	tenant, _ := ctx.Value(tenantKey{}).(uuid.UUID)
	if tenant == uuid.Nil {
		return "", errors.New("generation: tenant is required")
	}
	if opts.MaxTokens <= 0 || opts.MaxTokens > 8192 {
		return "", errors.New("generation: bounded output is required")
	}
	// UTF-8 bytes conservatively bound ordinary input tokens, plus protocol overhead.
	amount := int64(opts.MaxTokens) + 1024
	if opts.JSONSchema != nil {
		schema, err := json.Marshal(opts.JSONSchema)
		if err != nil {
			return "", err
		}
		amount += int64(len(schema))
	}
	for _, m := range msgs {
		amount += int64(len(m.Content) + len(m.Role) + 64)
	}
	conn, day, err := p.Store.reserve(ctx, tenant, amount)
	if err != nil {
		return "", err
	}
	defer release(conn)
	var usage *kernel.TokenUsage
	callback := opts.OnUsage
	opts.OnUsage = func(u kernel.TokenUsage) {
		usage = &u
		if callback != nil {
			callback(u)
		}
	}
	text, callErr := p.Provider.Chat(ctx, msgs, opts)
	charge := amount
	if usage != nil && usage.Prompt >= 0 && usage.Completion >= 0 && usage.Total > 0 && usage.Total >= usage.Prompt && usage.Total-usage.Prompt >= usage.Completion {
		if callErr == nil {
			charge = int64(usage.Total)
		} else {
			charge = max(amount, int64(usage.Total))
		}
	}
	// Cancellation of the caller must not cancel accounting. Failure retains reserve.
	settleCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if charge != amount {
		_, err = conn.Exec(settleCtx, `UPDATE generation_budgets SET spent=spent+$3 WHERE tenant_id=$1 AND day=$2`, tenant, day, charge-amount)
		if err != nil {
			slog.Error("generation budget settlement failed", "err", err)
			return "", err
		}
	}
	return text, callErr
}

// Cleanup keeps a bounded history, including companies no longer generating.
func (s *Store) Cleanup(ctx context.Context) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM resource_limits WHERE expires_at<=clock_timestamp();
 DELETE FROM generation_budgets WHERE day < (clock_timestamp() AT TIME ZONE 'UTC')::date-31`)
	return err
}
