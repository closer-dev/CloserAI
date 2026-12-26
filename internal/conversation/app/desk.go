package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"closerai/internal/conversation/domain"
	"closerai/internal/kernel"
	"closerai/internal/kernel/channel"
)

func (s *Service) List(ctx context.Context, tenant uuid.UUID, filter domain.Filter) ([]domain.Summary, error) {
	return s.repo.ListConversations(ctx, tenant, filter)
}

func (s *Service) Counts(ctx context.Context, tenant uuid.UUID, bot uuid.NullUUID) (map[kernel.ConversationStatus]int64, error) {
	return s.repo.CountConversationsByStatus(ctx, tenant, bot)
}

func (s *Service) Detail(ctx context.Context, tenant, id uuid.UUID, before int64) (domain.Conversation, []domain.Message, error) {
	conv, err := s.repo.GetConversation(ctx, tenant, id)
	if err != nil {
		return conv, nil, err
	}
	messages, err := s.repo.ListMessages(ctx, tenant, id, before, 100)
	return conv, messages, err
}

func (s *Service) Take(ctx context.Context, actor kernel.Identity, id uuid.UUID) error {
	return s.tx.Do(ctx, func(ctx context.Context) error {
		conv, err := s.repo.LockConversation(ctx, actor.TenantID, id)
		if err != nil {
			return err
		}
		taken, err := s.repo.TakeConversation(ctx, actor.TenantID, id, actor.UserID)
		if err != nil {
			return err
		}
		if !taken {
			return domain.ErrConflict
		}
		user := uuid.NullUUID{UUID: actor.UserID, Valid: true}
		return s.recordStatus(ctx, conv, kernel.StatusOperator, user, s.now(), "Специалист взял диалог.", uuid.Nil)
	})
}

func (s *Service) Release(ctx context.Context, actor kernel.Identity, id uuid.UUID) error {
	return s.tx.Do(ctx, func(ctx context.Context) error {
		conv, err := s.repo.LockConversation(ctx, actor.TenantID, id)
		if err != nil {
			return err
		}
		if conv.Status != kernel.StatusOperator && conv.Status != kernel.StatusWaitingOperator {
			return domain.ErrConflict
		}
		if !mayManage(conv, actor) {
			return domain.ErrForbidden
		}
		form, err := s.repo.CurrentReturn(ctx, conv)
		if err != nil {
			return err
		}
		if form.Step == domain.ReturnSubmitted {
			if conv.Status == kernel.StatusWaitingOperator {
				return nil
			}
			return s.changeStatus(ctx, conv, kernel.StatusWaitingOperator, uuid.NullUUID{}, "Заявка возвращена в очередь специалистов.")
		}
		return s.changeStatus(ctx, conv, kernel.StatusBot, uuid.NullUUID{}, "Диалог возвращён боту.")
	})
}

func (s *Service) Close(ctx context.Context, actor kernel.Identity, id uuid.UUID) error {
	return s.tx.Do(ctx, func(ctx context.Context) error {
		conv, err := s.repo.LockConversation(ctx, actor.TenantID, id)
		if err != nil {
			return err
		}
		if conv.Status == kernel.StatusClosed {
			return domain.ErrConflict
		}
		if !mayManage(conv, actor) {
			return domain.ErrForbidden
		}
		return s.changeStatus(ctx, conv, kernel.StatusClosed, uuid.NullUUID{UUID: actor.UserID, Valid: true}, "Диалог закрыт.")
	})
}

func (s *Service) CloseInactive(ctx context.Context, after time.Duration) error {
	before := s.now().Add(-after)
	keys, err := s.repo.ListInactive(ctx, before)
	if err != nil {
		return err
	}
	var result error
	for _, key := range keys {
		err := s.tx.Do(ctx, func(ctx context.Context) error {
			conv, err := s.repo.LockConversation(ctx, key.TenantID, key.ID)
			if errors.Is(err, domain.ErrNotFound) {
				return nil
			}
			if err != nil {
				return err
			}
			if conv.Status == kernel.StatusClosed || conv.Status == kernel.StatusWaitingOperator || !conv.LastMessageAt.Before(before) {
				return nil
			}
			form, err := s.repo.CurrentReturn(ctx, conv)
			if err != nil {
				return err
			}
			if form.Step == domain.ReturnSubmitted {
				return nil
			}
			return s.changeStatus(ctx, conv, kernel.StatusClosed, uuid.NullUUID{}, "Диалог закрыт из-за отсутствия активности.")
		})
		result = errors.Join(result, err)
	}
	return result
}

func (s *Service) SendOperator(ctx context.Context, actor kernel.Identity, id uuid.UUID, text string) ([]domain.Message, error) {
	return s.SendChecked(ctx, actor, id, text, 0)
}

func (s *Service) SendChecked(ctx context.Context, actor kernel.Identity, id uuid.UUID, text string, expected int64) ([]domain.Message, error) {
	text = strings.TrimSpace(text)
	if text == "" || !utf8.ValidString(text) || strings.ContainsRune(text, 0) || utf8.RuneCountInString(text) > 16000 {
		return nil, domain.ErrInvalidText
	}
	// Translation can involve a remote provider. Authorize before the call,
	// then re-check ownership and status under the send lock.
	out := text
	if s.support != nil {
		conv, err := s.repo.GetConversation(ctx, actor.TenantID, id)
		if err != nil {
			return nil, err
		}
		if conv.Status != kernel.StatusOperator {
			return nil, domain.ErrConflict
		}
		if !mayManage(conv, actor) {
			return nil, domain.ErrForbidden
		}
		out, err = s.support.Outgoing(ctx, supportChat(conv), text)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", domain.ErrTranslation, err)
		}
	}
	var messages []domain.Message
	var deliveryErr error
	sent := 0
	err := s.tx.Do(ctx, func(ctx context.Context) error {
		conv, err := s.repo.LockConversation(ctx, actor.TenantID, id)
		if err != nil {
			return err
		}
		if conv.Status != kernel.StatusOperator {
			return domain.ErrConflict
		}
		if !mayManage(conv, actor) {
			return domain.ErrForbidden
		}
		if expected != 0 {
			if !conv.AssignedUserID.Valid || conv.AssignedUserID.UUID != actor.UserID {
				return domain.ErrConflict
			}
			current, err := s.repo.ListMessages(ctx, actor.TenantID, id, 0, 1)
			if err != nil {
				return err
			}
			if len(current) == 0 || current[0].ID != expected {
				return domain.ErrConflict
			}
		}
		messages, deliveryErr = s.deliver(ctx, conv, kernel.SenderOperator,
			uuid.NullUUID{UUID: actor.UserID, Valid: true}, out, nil, channel.Presentation{}, &sent)
		if len(messages) > 0 && out != text {
			if err := s.InternalNote(ctx, conv.TenantID, conv.ID, "Оригинал сообщения специалиста\n"+text); err != nil {
				return err
			}
		}
		if errors.Is(deliveryErr, ErrPermanent) {
			return deliveryErr
		}
		return nil
	})
	if err != nil {
		if sent > 0 {
			return nil, fmt.Errorf("%w: сообщение отправлено, но транзакция не сохранена: %w", ErrPermanent, err)
		}
		return nil, err
	}
	return messages, deliveryErr
}

func mayManage(conv domain.Conversation, actor kernel.Identity) bool {
	return actor.Role == kernel.RoleOwner || !conv.AssignedUserID.Valid || actor.UserID == conv.AssignedUserID.UUID
}

func (s *Service) changeStatus(ctx context.Context, conv domain.Conversation, next kernel.ConversationStatus, actor uuid.NullUUID, text string) error {
	return s.changeEpisodeStatus(ctx, conv, next, actor, text, uuid.Nil)
}

func (s *Service) changeEpisodeStatus(ctx context.Context, conv domain.Conversation, next kernel.ConversationStatus, actor uuid.NullUUID, text string, episode uuid.UUID) error {
	now := s.now()
	changed, err := s.repo.SetStatus(ctx, conv, next, now)
	if err != nil {
		return err
	}
	if !changed {
		return domain.ErrConflict
	}
	return s.recordStatus(ctx, conv, next, actor, now, text, episode)
}

func (s *Service) recordStatus(ctx context.Context, conv domain.Conversation, next kernel.ConversationStatus, actor uuid.NullUUID, now time.Time, text string, episode uuid.UUID) error {
	if s.support != nil {
		chat := supportChat(conv)
		chat.EpisodeID = episode
		if err := s.support.Status(ctx, chat, next, text); err != nil {
			return err
		}
	}
	if next != kernel.StatusBot {
		if err := s.repo.FinishQuestions(ctx, conv.TenantID, conv.ID, nil); err != nil {
			return err
		}
	}
	msg, _, err := s.repo.AddMessage(ctx, conv.TenantID, domain.Message{
		ConversationID: conv.ID, Sender: kernel.SenderSystem, Text: text, CreatedAt: now,
	})
	if err != nil {
		return err
	}
	changed := kernel.ConversationStatusChanged{
		TenantID: conv.TenantID, ConversationID: conv.ID, From: conv.Status, To: next, ChangedAt: now,
	}
	if next == kernel.StatusOperator {
		changed.AssignedUserID = actor
	}
	s.events.Publish(ctx, changed, messageCreated(conv.TenantID, msg))
	if next == kernel.StatusClosed {
		s.events.Publish(ctx, kernel.ConversationClosed{
			TenantID: conv.TenantID, ConversationID: conv.ID, ClosedBy: actor, ClosedAt: now,
		})
	}
	return nil
}

func (s *Service) InternalNote(ctx context.Context, tenant, conv uuid.UUID, text string) error {
	msg, _, err := s.repo.AddMessage(ctx, tenant, domain.Message{ConversationID: conv, Sender: kernel.SenderSystem, Text: text, CreatedAt: s.now()})
	if err == nil {
		s.events.Publish(ctx, messageCreated(tenant, msg))
	}
	return err
}
