package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"closerai/internal/conversation/domain"
	"closerai/internal/conversation/infra/postgres/sqlcgen"
	"closerai/internal/kernel"
)

func storedReturn(row sqlcgen.CurrentReturnRow, err error) (domain.ReturnRequest, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ReturnRequest{}, nil
	}
	return domain.ReturnRequest{Number: row.Number, Step: row.Step, OrderNumber: row.OrderNumber,
		Reason: row.Reason, Stage: row.Stage, Status: kernel.ConversationStatus(row.Status)}, err
}

func (r *Repository) CurrentReturn(ctx context.Context, c domain.Conversation) (domain.ReturnRequest, error) {
	return storedReturn(r.q(ctx).CurrentReturn(ctx, sqlcgen.CurrentReturnParams{TenantID: c.TenantID, ID: c.ID}))
}

func (r *Repository) LastSubmittedReturn(ctx context.Context, c domain.Conversation) (domain.ReturnRequest, error) {
	row, err := r.q(ctx).LastSubmittedReturn(ctx, sqlcgen.LastSubmittedReturnParams{TenantID: c.TenantID, BotID: c.BotID, CustomerID: c.CustomerID})
	return storedReturn(sqlcgen.CurrentReturnRow(row), err)
}

func (r *Repository) SaveReturn(ctx context.Context, c domain.Conversation, form domain.ReturnRequest) error {
	q := r.q(ctx)
	var count int64
	var err error
	if form.Number == 0 {
		count, err = q.CreateReturn(ctx, sqlcgen.CreateReturnParams{TenantID: c.TenantID, ID: c.ID})
	} else {
		count, err = q.UpdateReturn(ctx, sqlcgen.UpdateReturnParams{TenantID: c.TenantID, ConversationID: c.ID,
			Number: form.Number, Step: form.Step, OrderNumber: form.OrderNumber, Reason: form.Reason})
	}
	if err == nil && count != 1 {
		return domain.ErrConflict
	}
	return err
}

func (r *Repository) DropReturnDraft(ctx context.Context, c domain.Conversation) error {
	return r.q(ctx).DropReturnDraft(ctx, sqlcgen.DropReturnDraftParams{TenantID: c.TenantID, ID: c.ID})
}

func (r *Repository) SaveReturnPrompt(ctx context.Context, c domain.Conversation, prompt domain.ReturnPrompt) error {
	return r.q(ctx).SaveReturnPrompt(ctx, sqlcgen.SaveReturnPromptParams{TenantID: c.TenantID, ConversationID: c.ID,
		MessageID: prompt.MessageID, Body: prompt.Body, Keyboard: prompt.Keyboard})
}

func (r *Repository) CurrentReturnPrompt(ctx context.Context, c domain.Conversation) (domain.ReturnPrompt, error) {
	row, err := r.q(ctx).CurrentReturnPrompt(ctx, sqlcgen.CurrentReturnPromptParams{TenantID: c.TenantID, ID: c.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ReturnPrompt{}, nil
	}
	return domain.ReturnPrompt(row), err
}

func (r *Repository) MarkReturnPromptDelivered(ctx context.Context, c domain.Conversation, id int64) error {
	return r.q(ctx).MarkReturnPromptDelivered(ctx, sqlcgen.MarkReturnPromptDeliveredParams{TenantID: c.TenantID, ID: c.ID, MessageID: id})
}
