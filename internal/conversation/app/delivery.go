package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"closerai/internal/conversation/domain"
	"closerai/internal/kernel"
	"closerai/internal/kernel/channel"
)

// Reconcile before invoking the model, so a failed provider cannot prevent
// recovery of a send performed by a previous process.
func (s *Service) recoverDelivery(ctx context.Context, conv domain.Conversation, message int64) (bool, error) {
	var recovered bool
	var uncertain bool
	err := s.tx.Do(ctx, func(ctx context.Context) error {
		current, err := s.repo.LockConversation(ctx, conv.TenantID, conv.ID)
		if err != nil {
			return err
		}
		state, err := s.repo.Delivery(ctx, conv.TenantID, conv.ID, message)
		if err != nil {
			return err
		}
		recovered = state != ""
		if state == domain.DeliveryUncertain {
			uncertain = true
			return s.resolveDelivery(ctx, current, message)
		}
		return nil
	})
	if err != nil {
		return recovered, err
	}
	if uncertain {
		return true, fmt.Errorf("%w: previous delivery reconciled; automatic send suppressed", ErrPermanent)
	}
	return recovered, nil
}

func (s *Service) resolveDelivery(ctx context.Context, conv domain.Conversation, message int64) error {
	if err := s.deliveryUncertain(ctx, conv); err != nil {
		return err
	}
	return s.repo.ResolveDelivery(ctx, conv.TenantID, conv.ID, message)
}

func (s *Service) RecoverDeliveries(ctx context.Context) error {
	attempts, err := s.repo.UncertainDeliveries(ctx)
	if err != nil {
		return err
	}
	var result error
	for _, a := range attempts {
		_, err := s.recoverDelivery(ctx, domain.Conversation{ID: a.ConversationID, TenantID: a.TenantID}, a.MessageID)
		if errors.Is(err, domain.ErrNotFound) || errors.Is(err, ErrPermanent) {
			continue
		}
		result = errors.Join(result, err)
	}
	orphans, err := s.repo.OrphanQuestions(ctx)
	if err != nil {
		return errors.Join(result, err)
	}
	for _, a := range orphans {
		err := s.tx.Do(ctx, func(c context.Context) error {
			conv, err := s.repo.LockConversation(c, a.TenantID, a.ConversationID)
			if errors.Is(err, domain.ErrNotFound) {
				return nil
			}
			if err != nil {
				return err
			}
			if !conv.BotReplies() {
				return nil
			}
			pending, err := s.repo.Pending(c, a.TenantID, a.ConversationID, 1)
			if err != nil {
				return err
			}
			if len(pending) == 0 || pending[0].ID != a.MessageID {
				return nil
			}
			// A send may have started since the sweep snapshot. Reconcile it;
			// never let orphan recovery bypass a delivery fence.
			state, err := s.repo.Delivery(c, a.TenantID, a.ConversationID, a.MessageID)
			if err != nil {
				return err
			}
			if state == domain.DeliveryUncertain {
				return s.resolveDelivery(c, conv, a.MessageID)
			}
			if state == domain.DeliveryCompleted {
				return nil
			}
			return s.replies.ScheduleReply(c, ReplyTask{TenantID: a.TenantID, ConversationID: a.ConversationID, MessageID: a.MessageID})
		})
		result = errors.Join(result, err)
	}
	return result
}

// Only an explicit rejection is safe to retry. A timeout/disconnect can happen
// after Telegram accepted the request and is therefore an ambiguous outcome.
func confirmedNotSent(err error) bool {
	var rate *channel.RateLimit
	var rejected *channel.NotSent
	return errors.As(err, &rate) || errors.As(err, &rejected) || errors.Is(err, domain.ErrChatUnavailable)
}

func (s *Service) deliveryUncertain(ctx context.Context, conv domain.Conversation) error {
	if conv.BotReplies() {
		return s.changeStatus(ctx, conv, kernel.StatusWaitingOperator, uuid.NullUUID{},
			"Результат отправки ответа в Telegram неизвестен. Автоматический повтор остановлен; специалисту нужно проверить переписку и ответить клиенту.")
	}
	return s.repo.FinishQuestions(ctx, conv.TenantID, conv.ID, nil)
}

// FailReply exposes exhausted delivery retries as work for an operator.
func (s *Service) FailReply(ctx context.Context, task ReplyTask) error {
	return s.tx.Do(ctx, func(ctx context.Context) error {
		conv, err := s.repo.LockConversation(ctx, task.TenantID, task.ConversationID)
		if errors.Is(err, domain.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if !conv.BotReplies() {
			return nil
		}
		return s.changeStatus(ctx, conv, kernel.StatusWaitingOperator, uuid.NullUUID{},
			"Не удалось отправить ответ в Telegram после ограниченного числа попыток. Требуется помощь специалиста.")
	})
}
