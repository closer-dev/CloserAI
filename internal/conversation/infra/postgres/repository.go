// Package postgres — реализация репозитория контекста conversation на sqlc.
package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"closerai/internal/conversation/domain"
	"closerai/internal/conversation/infra/postgres/sqlcgen"
	"closerai/internal/kernel"
	"closerai/internal/platform/db"
)

type Repository struct {
	pool *pgxpool.Pool
	tx   *db.TxManager
}

var _ domain.Repository = (*Repository)(nil)

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool, tx: db.NewTxManager(pool)}
}

func (r *Repository) q(ctx context.Context) *sqlcgen.Queries {
	return sqlcgen.New(db.Executor(ctx, r.pool))
}

func (r *Repository) UpsertCustomer(ctx context.Context, c domain.Customer) (domain.Customer, error) {
	row, err := r.q(ctx).UpsertCustomer(ctx, sqlcgen.UpsertCustomerParams{
		TenantID:  c.TenantID,
		TgUserID:  c.TgUserID,
		Username:  c.Username,
		FirstName: c.FirstName,
		LastName:  c.LastName,
	})
	if err != nil {
		return domain.Customer{}, fmt.Errorf("conversation: upsert customer: %w", err)
	}
	return domain.Customer{
		ID: row.ID, TenantID: row.TenantID, TgUserID: row.TgUserID,
		Username: row.Username, FirstName: row.FirstName, LastName: row.LastName,
	}, nil
}

func (r *Repository) OpenConversation(ctx context.Context, tenantID, botID, customerID uuid.UUID) (domain.Conversation, error) {
	var conv domain.Conversation
	// Блокировка FOR UPDATE имеет смысл только в транзакции; если вызывающий
	// её не открыл, открываем свою (вложенный Do переиспользует внешнюю).
	err := r.tx.Do(ctx, func(ctx context.Context) error {
		q := r.q(ctx)
		key := sqlcgen.LockOpenConversationParams{TenantID: tenantID, BotID: botID, CustomerID: customerID}
		row, err := q.LockOpenConversation(ctx, key)
		if errors.Is(err, pgx.ErrNoRows) {
			if _, err = q.InsertConversation(ctx, sqlcgen.InsertConversationParams(key)); err != nil {
				return fmt.Errorf("conversation: insert: %w", err)
			}
			// Вставили мы или параллельная транзакция (тогда ждём её коммита
			// на блокировке) — диалог теперь есть.
			row, err = q.LockOpenConversation(ctx, key)
		}
		if err != nil {
			return fmt.Errorf("conversation: open: %w", err)
		}
		conv = conversationFromRow(sqlcgen.GetConversationRow(row))
		return nil
	})
	return conv, err
}

func (r *Repository) GetConversation(ctx context.Context, tenantID, id uuid.UUID) (domain.Conversation, error) {
	row, err := r.q(ctx).GetConversation(ctx, sqlcgen.GetConversationParams{TenantID: tenantID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Conversation{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Conversation{}, fmt.Errorf("conversation: get: %w", err)
	}
	return conversationFromRow(row), nil
}

func (r *Repository) AddMessage(ctx context.Context, tenantID uuid.UUID, m domain.Message) (domain.Message, bool, error) {
	var (
		saved domain.Message
		added bool
	)
	err := r.tx.Do(ctx, func(ctx context.Context) error {
		q := r.q(ctx)
		var sources []byte
		if len(m.Sources) != 0 {
			var err error
			sources, err = json.Marshal(m.Sources)
			if err != nil {
				return err
			}
		}
		row, err := q.InsertMessage(ctx, sqlcgen.InsertMessageParams{
			ConversationID: m.ConversationID,
			Sender:         string(m.Sender),
			UserID:         m.UserID,
			Body:           m.Text,
			TgMessageID:    pgtype.Int8{Int64: m.TgMessageID, Valid: m.TgMessageID != 0},
			SentAt:         m.CreatedAt,
			TenantID:       tenantID,
			Sources:        sources,
			Attachment:     m.Attachment,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // повтор: такое сообщение Telegram уже сохранено
		}
		if err != nil {
			return fmt.Errorf("conversation: insert message: %w", err)
		}
		if err := q.TouchConversation(ctx, sqlcgen.TouchConversationParams{
			TenantID: tenantID, ID: m.ConversationID, LastMessageAt: row.CreatedAt,
		}); err != nil {
			return fmt.Errorf("conversation: touch: %w", err)
		}
		saved, added = messageFromRow(row), true
		return nil
	})
	return saved, added, err
}

func (r *Repository) GetMessage(ctx context.Context, tenantID, conversationID uuid.UUID, id int64) (domain.Message, error) {
	row, err := r.q(ctx).GetMessage(ctx, sqlcgen.GetMessageParams{
		TenantID: tenantID, ConversationID: conversationID, ID: id,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Message{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Message{}, fmt.Errorf("conversation: get message: %w", err)
	}
	return messageFromRow(row), nil
}

func conversationFromRow(row sqlcgen.GetConversationRow) domain.Conversation {
	return domain.Conversation{
		ID:         row.ID,
		TenantID:   row.TenantID,
		BotID:      row.BotID,
		CustomerID: row.CustomerID,
		ChatID:     row.ChatID,
		Demo:       row.ChatID < 0, Site: row.ChatID <= -5000000000000000,
		Status:         kernel.ConversationStatus(row.Status),
		AssignedUserID: row.AssignedUserID,
		LastMessageAt:  row.LastMessageAt,
		CreatedAt:      row.CreatedAt,
		ClosedAt:       row.ClosedAt,
	}
}

func messageFromRow(row sqlcgen.Message) domain.Message {
	var sources []kernel.Source
	if len(row.Sources) > 0 {
		_ = json.Unmarshal(row.Sources, &sources)
	}
	return domain.Message{
		Sources: sources, Attachment: row.Attachment,
		ID:             row.ID,
		ConversationID: row.ConversationID,
		Sender:         kernel.Sender(row.Sender),
		UserID:         row.UserID,
		Text:           row.Text,
		TgMessageID:    row.TgMessageID.Int64,
		CreatedAt:      row.CreatedAt,
	}
}

func (r *Repository) ReceiveTelegram(ctx context.Context, tenantID, botID uuid.UUID, chatID, messageID int64) (bool, error) {
	n, err := r.q(ctx).ReceiveTelegramMessage(ctx, sqlcgen.ReceiveTelegramMessageParams{
		TenantID: tenantID, BotID: botID, ChatID: chatID, MessageID: messageID,
	})
	return n != 0, err
}

func (r *Repository) LockConversation(ctx context.Context, tenantID, id uuid.UUID) (domain.Conversation, error) {
	row, err := r.q(ctx).LockConversation(ctx, sqlcgen.LockConversationParams{TenantID: tenantID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Conversation{}, domain.ErrNotFound
	}
	return conversationFromRow(sqlcgen.GetConversationRow(row)), err
}

func (r *Repository) ListConversations(ctx context.Context, tenantID uuid.UUID, filter domain.Filter) ([]domain.Summary, error) {
	rows, err := r.q(ctx).ListConversations(ctx, sqlcgen.ListConversationsParams{
		TenantID: tenantID, BotID: filter.BotID, Status: string(filter.Status), Search: filter.Query,
		PageOffset: filter.Offset, PageSize: filter.Limit,
	})
	if err != nil {
		return nil, err
	}
	convs := make([]domain.Summary, 0, len(rows))
	for _, row := range rows {
		convs = append(convs, domain.Summary{Conversation: domain.Conversation{
			ID: row.ID, TenantID: row.TenantID, BotID: row.BotID, CustomerID: row.CustomerID,
			ChatID: row.ChatID, Demo: row.ChatID < 0, Site: row.ChatID <= -5000000000000000, Status: kernel.ConversationStatus(row.Status), AssignedUserID: row.AssignedUserID,
			LastMessageAt: row.LastMessageAt, CreatedAt: row.CreatedAt, ClosedAt: row.ClosedAt,
		}, Username: row.Username, FirstName: row.FirstName, LastName: row.LastName})
	}
	return convs, nil
}

func (r *Repository) CountConversationsByStatus(ctx context.Context, tenantID uuid.UUID, bot uuid.NullUUID) (map[kernel.ConversationStatus]int64, error) {
	rows, err := r.q(ctx).CountConversationsByStatus(ctx, sqlcgen.CountConversationsByStatusParams{TenantID: tenantID, BotID: bot})
	if err != nil {
		return nil, err
	}
	counts := make(map[kernel.ConversationStatus]int64, len(rows))
	for _, row := range rows {
		counts[kernel.ConversationStatus(row.Status)] = row.Total
	}
	return counts, nil
}

func (r *Repository) ListMessages(ctx context.Context, tenantID, conversationID uuid.UUID, before int64, limit int32) ([]domain.Message, error) {
	rows, err := r.q(ctx).ListMessages(ctx, sqlcgen.ListMessagesParams{
		TenantID: tenantID, ConversationID: conversationID, BeforeID: before, PageSize: limit,
	})
	if err != nil {
		return nil, err
	}
	messages := make([]domain.Message, 0, len(rows))
	for i := len(rows) - 1; i >= 0; i-- {
		messages = append(messages, messageFromRow(sqlcgen.Message(rows[i])))
	}
	return messages, nil
}

func (r *Repository) TakeConversation(ctx context.Context, tenantID, id, operatorID uuid.UUID) (bool, error) {
	n, err := r.q(ctx).TakeConversation(ctx, sqlcgen.TakeConversationParams{
		TenantID: tenantID, ID: id, OperatorID: uuid.NullUUID{UUID: operatorID, Valid: true},
	})
	return n != 0, err
}

func (r *Repository) SetStatus(ctx context.Context, conv domain.Conversation, status kernel.ConversationStatus, now time.Time) (bool, error) {
	n, err := r.q(ctx).SetConversationStatus(ctx, sqlcgen.SetConversationStatusParams{
		TenantID: conv.TenantID, ID: conv.ID, OldStatus: string(conv.Status),
		NextStatus: string(status), ChangedAt: now,
	})
	return n != 0, err
}

func (r *Repository) ListInactive(ctx context.Context, before time.Time) ([]domain.Key, error) {
	rows, err := r.q(ctx).ListInactiveConversations(ctx, before)
	if err != nil {
		return nil, err
	}
	keys := make([]domain.Key, 0, len(rows))
	for _, row := range rows {
		keys = append(keys, domain.Key(row))
	}
	return keys, nil
}
