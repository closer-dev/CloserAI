package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/google/uuid"

	"closerai/internal/conversation/domain"
	"closerai/internal/kernel"
	"closerai/internal/kernel/channel"
)

// Once a turn reaches this size it gets an answer even if typing continues.
const turnLimit = 4

var ErrTurnBusy = errors.New("another worker is answering this conversation")
var superseded = errors.New("new customer message")

type activeTurn struct {
	latest int64
	cancel context.CancelCauseFunc
}
type activeTurns struct {
	mu      sync.Mutex
	entries map[uuid.UUID]*activeTurn
}

func (a *activeTurns) notify(t ReplyTask) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if f := a.entries[t.ConversationID]; f != nil && t.MessageID > f.latest {
		f.latest = t.MessageID
		if f.cancel != nil {
			f.cancel(superseded)
		}
	}
}

func (a *activeTurns) begin(id uuid.UUID) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.entries[id] != nil {
		return false
	}
	if a.entries == nil {
		a.entries = make(map[uuid.UUID]*activeTurn)
	}
	a.entries[id] = &activeTurn{}
	return true
}

func (a *activeTurns) end(id uuid.UUID) { a.mu.Lock(); delete(a.entries, id); a.mu.Unlock() }

func (a *activeTurns) watch(ctx context.Context, id uuid.UUID, batch []domain.Message) (context.Context, context.CancelCauseFunc) {
	ctx, cancel := context.WithCancelCause(ctx)
	a.mu.Lock()
	defer a.mu.Unlock()
	f := a.entries[id]
	f.cancel = nil
	newest := batch[len(batch)-1].ID
	if len(batch) < turnLimit {
		f.cancel = cancel
		if f.latest > newest {
			cancel(superseded)
		}
	}
	f.latest = newest
	return ctx, cancel
}

func isQuestion(m domain.Message) bool {
	return m.Command() == "" && courtesy(m.Text) == "" && !(m.Attachment && strings.HasPrefix(m.Text, domain.AttachmentLabel))
}

func sameTurn(a, b []domain.Message) bool {
	return slices.EqualFunc(a, b, func(x, y domain.Message) bool { return x.ID == y.ID })
}

func (s *Service) replyTurn(ctx context.Context, conv domain.Conversation) error {
	if !s.turns.begin(conv.ID) {
		return ErrTurnBusy
	}
	defer s.turns.end(conv.ID)
	for ctx.Err() == nil {
		batch, err := s.repo.Pending(ctx, conv.TenantID, conv.ID, turnLimit)
		if err != nil || len(batch) == 0 {
			return err
		}
		if recovered, err := s.recoverDelivery(ctx, conv, batch[0].ID); recovered || err != nil {
			return err
		}
		generation, cancel := s.turns.watch(ctx, conv.ID, batch)
		ordered := slices.Clone(batch)
		// Webhook workers can persist adjacent Telegram updates in reverse order.
		slices.SortStableFunc(ordered, func(a, b domain.Message) int {
			if a.TgMessageID > 0 && b.TgMessageID > 0 {
				return cmp.Compare(a.TgMessageID, b.TgMessageID)
			}
			return cmp.Compare(a.ID, b.ID)
		})
		parts, err := s.generateTurn(generation, conv, ordered, batch[0].ID)
		replaced := errors.Is(context.Cause(generation), superseded)
		cancel(nil)
		if replaced {
			continue
		}
		if err != nil {
			return err
		}
		err = s.sendTurn(ctx, conv, batch, ordered, parts)
		if err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (s *Service) generateTurn(ctx context.Context, conv domain.Conversation, messages []domain.Message, first int64) ([]kernel.ReplyPart, error) {
	if len(messages) == 1 {
		a, err := s.answerQuestion(ctx, conv, messages[0])
		return []kernel.ReplyPart{{Messages: []int{1}, Text: a.Text, Sources: a.Sources, Handoff: a.Handoff, Reason: a.Reason, Detail: a.Detail}}, err
	}
	history, err := s.repo.ListMessages(ctx, conv.TenantID, conv.ID, first, 8)
	if err != nil {
		return nil, err
	}
	stop := s.typingWhile(ctx, conv)
	defer stop()
	var messageIDs []int64
	questions := make([]string, len(messages))
	quotes := make([]string, len(messages))
	for i, m := range messages {
		messageIDs = append(messageIDs, m.ID)
		quotes[i] = m.QuotedAnswer
		questions[i] = s.expandQuestion(m.Text)
	}
	return s.answers.AnswerSeries(ctx, AnswerRequest{TenantID: conv.TenantID, BotID: conv.BotID, ConversationID: conv.ID, History: history, Quotes: quotes, MessageIDs: messageIDs}, questions)
}

func (s *Service) sendTurn(ctx context.Context, conv domain.Conversation, snapshot, ordered []domain.Message, parts []kernel.ReplyPart) error {
	var sendErr error
	sent := 0
	armed := false
	err := s.tx.Do(ctx, func(ctx context.Context) error {
		current, err := s.repo.LockConversation(ctx, conv.TenantID, conv.ID)
		if errors.Is(err, domain.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if !current.BotReplies() {
			return s.repo.FinishQuestions(ctx, conv.TenantID, conv.ID, nil)
		}
		pending, err := s.repo.Pending(ctx, conv.TenantID, conv.ID, turnLimit+1)
		if err != nil {
			return err
		}
		if !sameTurn(snapshot, pending[:min(len(pending), turnLimit)]) {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		state, err := s.repo.BeginDelivery(ctx, conv.TenantID, conv.ID, snapshot[0].ID)
		if err != nil {
			return err
		}
		switch state {
		case domain.DeliveryCompleted:
			return nil
		case domain.DeliveryUncertain:
			sendErr = fmt.Errorf("%w: previous Telegram delivery has an unknown outcome", ErrPermanent)
			return s.resolveDelivery(ctx, current, snapshot[0].ID)
		}
		armed = true
		for _, part := range parts {
			ids := make([]int64, 0, len(part.Messages))
			for _, number := range part.Messages {
				ids = append(ids, ordered[number-1].ID)
			}
			handoff := part.Handoff && len(parts) == 1 && (len(pending) == len(snapshot) || part.Reason == "operator_requested")
			episode := uuid.New()

			style := channel.Presentation{}
			text := part.Text
			if handoff {
				text += "\n\n" + reference(current)
				style = s.keyboard(kernel.StatusWaitingOperator, false)
			} else if part.Handoff {
				text = "По этому вопросу в базе пока нет точного ответа. Можно позвать специалиста командой /operator."
			}
			if !current.Demo && s.support != nil && !handoff {
				buttons := []string{"/need_staff " + episode.String()}
				if !part.Handoff {
					buttons = append([]string{"/helped " + episode.String()}, buttons...)
				}
				style = channel.SupportButtons([][]string{buttons})
			}
			style.ReplyTo = ordered[part.Messages[0]-1].TgMessageID
			delivered, err := s.deliver(ctx, current, kernel.SenderBot, uuid.NullUUID{}, text, part.Sources, style, &sent)
			if err != nil {
				sendErr = err
				if sent == 0 && len(delivered) == 0 && confirmedNotSent(err) && !errors.Is(err, domain.ErrChatUnavailable) {
					return s.repo.FinishDelivery(ctx, conv.TenantID, conv.ID, snapshot[0].ID, false)
				}
				sendErr = fmt.Errorf("%w: %w", ErrPermanent, err)
				if errors.Is(err, domain.ErrChatUnavailable) {
					if err := s.repo.FinishQuestions(ctx, conv.TenantID, conv.ID, nil); err != nil {
						return err
					}
					return s.repo.FinishDelivery(ctx, conv.TenantID, conv.ID, snapshot[0].ID, true)
				}
				return s.resolveDelivery(ctx, current, snapshot[0].ID)
			}
			if err := s.repo.FinishQuestions(ctx, conv.TenantID, conv.ID, ids); err != nil {
				return err
			}
			if s.support != nil && !current.Demo && len(delivered) > 0 {
				reason := part.Detail
				if reason == "" {
					reason = part.Reason
				}
				if err := s.support.Episode(ctx, supportChat(current), kernel.Episode{ID: episode, Question: ids[0], Answer: delivered[0].ID, Reason: reason, Series: len(ordered) > 1, Unresolved: part.Handoff, Queued: handoff}); err != nil {
					return err
				}
			}
			if part.Handoff {
				if s.support != nil {
					for _, n := range part.Messages {
						m := ordered[n-1]
						if err := s.support.Gap(ctx, supportChat(current), m.ID, m.Text, part.Reason); err != nil {
							return err
						}
					}
				}
				if !handoff {
					continue
				}
				if err := s.changeEpisodeStatus(ctx, current, kernel.StatusWaitingOperator, uuid.NullUUID{}, "Диалог передан специалисту.", episode); err != nil {
					return err
				}
			}
		}
		return s.repo.FinishDelivery(ctx, conv.TenantID, conv.ID, snapshot[0].ID, true)
	})
	if err != nil && armed {
		// Retry only to reconcile the durable fence, never to repeat the send.
		return fmt.Errorf("Telegram delivery requires reconciliation: %v", err)
	}
	if err != nil {
		return err
	}
	return sendErr
}
