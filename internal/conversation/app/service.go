// Package app — прикладной слой контекста conversation: приём сообщений
// клиентов и ответы бота. Публичный API контекста.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"closerai/internal/conversation/domain"
	"closerai/internal/kernel"
	"closerai/internal/kernel/channel"
)

// ErrPermanent помечает ошибки, при которых повтор задачи не поможет или
// навредит (например, ответ уже ушёл клиенту). Воркер не ретраит такие задачи.
var ErrPermanent = errors.New("conversation: permanent failure")

// ---------- порты ----------

// TxManager — unit of work (реализация: platform/db.TxManager).
type TxManager interface {
	Do(ctx context.Context, fn func(ctx context.Context) error) error
}

// Events публикует доменные события (реализация: platform/eventbus.Bus).
type Events interface {
	Publish(ctx context.Context, events ...kernel.Event)
}

// ReplyTask — ответить клиенту на сообщение MessageID.
type ReplyTask struct {
	TenantID       uuid.UUID
	ConversationID uuid.UUID
	MessageID      int64
}

// ReplyScheduler ставит ответ бота в очередь задач. Внутри транзакции задача
// ставится в неё же: сообщение и задача на ответ появятся вместе.
type ReplyScheduler interface {
	ScheduleReply(ctx context.Context, t ReplyTask) error
}

// AnswerRequest — вопрос клиента, на который нужен ответ бота.
type AnswerRequest struct {
	MessageIDs     []int64
	Quotes         []string
	TenantID       uuid.UUID
	BotID          uuid.UUID
	ConversationID uuid.UUID
	Question       string
	History        []domain.Message
}

type Answer struct {
	Detail  string
	Text    string
	Sources []kernel.Source
	Handoff bool
	Reason  string
}

type AnswerProvider interface {
	AnswerSeries(context.Context, AnswerRequest, []string) ([]kernel.ReplyPart, error)
	Answer(context.Context, AnswerRequest) (Answer, error)
}

// BotProfile provides the greeting configured for a bot.
type BotProfile interface {
	Greeting(ctx context.Context, tenantID, botID uuid.UUID) (string, error)
}

type Support interface {
	Episode(context.Context, kernel.SupportChat, kernel.Episode) error
	Command(string) bool
	ResolveLookup(context.Context, kernel.SupportChat, string, string) (string, error)
	Voice(context.Context, kernel.SupportChat, string, bool, string) (string, kernel.SupportReply, error)
	IncomingLanguage(context.Context, kernel.SupportChat, int64, string) error
	Outgoing(context.Context, kernel.SupportChat, string) (string, error)
	Claim(context.Context, kernel.SupportChat, string) (string, error)
	Status(context.Context, kernel.SupportChat, kernel.ConversationStatus, string) error
	Gap(context.Context, kernel.SupportChat, int64, string, string) error
	Handle(context.Context, kernel.SupportChat, string) (kernel.SupportReply, error)
}

type Deps struct {
	Support Support
	Repo    domain.Repository
	Tx      TxManager
	Events  Events
	Replies ReplyScheduler
	Answers AnswerProvider
	Bots    BotProfile
	Sender  channel.Sender
	DemoFAQ bool
	Now     func() time.Time // nil — time.Now
}

type Service struct {
	support Support
	turns   activeTurns
	repo    domain.Repository
	tx      TxManager
	events  Events
	replies ReplyScheduler
	answers AnswerProvider
	bots    BotProfile
	sender  channel.Sender
	demoFAQ bool
	now     func() time.Time
}

func NewService(d Deps) (*Service, error) {
	if d.Repo == nil || d.Tx == nil || d.Events == nil || d.Replies == nil ||
		d.Answers == nil || d.Bots == nil || d.Sender == nil {
		return nil, errors.New("conversation: не все зависимости переданы")
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	return &Service{
		support: d.Support, repo: d.Repo, tx: d.Tx, events: d.Events, replies: d.Replies,
		answers: d.Answers, bots: d.Bots, sender: d.Sender, demoFAQ: d.DemoFAQ, now: d.Now,
	}, nil
}

// ---------- входящее сообщение ----------

// CustomerProfile — кто написал (данные профиля Telegram).
type CustomerProfile struct {
	TgUserID  int64
	Username  string
	FirstName string
	LastName  string
}

// Incoming — текстовое сообщение клиента боту (в личном чате).
type Incoming struct {
	Spoken       bool
	VoiceProblem string
	QuotedAnswer string
	TenantID     uuid.UUID
	BotID        uuid.UUID
	Customer     CustomerProfile
	Text         string
	Attachment   bool
	ChatID       int64
	TgMessageID  int64
	SentAt       time.Time // zero — сейчас
}

// HandleIncoming сохраняет сообщение клиента в его открытый диалог (создавая
// клиента и диалог при необходимости) и, если диалог ведёт бот, ставит задачу
// на ответ. Повтор того же апдейта Telegram ничего не делает.
func (s *Service) HandleIncoming(ctx context.Context, in Incoming) error {
	text := strings.TrimSpace(in.Text)
	if text == "" {
		if !in.Attachment {
			return nil
		}
		text = domain.AttachmentLabel
	}
	sentAt := in.SentAt
	if sentAt.IsZero() {
		sentAt = s.now()
	}

	var queued ReplyTask
	err := s.tx.Do(ctx, func(ctx context.Context) error {
		if in.ChatID != 0 && in.TgMessageID != 0 {
			added, err := s.repo.ReceiveTelegram(ctx, in.TenantID, in.BotID, in.ChatID, in.TgMessageID)
			if err != nil || !added {
				return err
			}
		}
		cust, err := s.repo.UpsertCustomer(ctx, domain.Customer{
			TenantID:  in.TenantID,
			TgUserID:  in.Customer.TgUserID,
			Username:  in.Customer.Username,
			FirstName: in.Customer.FirstName,
			LastName:  in.Customer.LastName,
		})
		if err != nil {
			return err
		}
		conv, err := s.repo.OpenConversation(ctx, in.TenantID, in.BotID, cust.ID)
		if err != nil {
			return err
		}
		lastPrompt, err := s.repo.CurrentReturnPrompt(ctx, conv)
		if err != nil {
			return err
		}
		late := in.TgMessageID > 0 && in.TgMessageID < lastPrompt.TelegramID
		var voiceReply kernel.SupportReply
		if late && strings.HasPrefix(text, "/start") && strings.Contains(text, "claim_") {
			text = "[Ссылка привязки]"
		}
		if s.support != nil && !late {
			if !in.Spoken {
				text, err = s.support.Claim(ctx, supportChat(conv), text)
				if err != nil {
					return err
				}
			}
			text, voiceReply, err = s.support.Voice(ctx, supportChat(conv), text, in.Spoken, in.VoiceProblem)
			if err != nil {
				return err
			}
		}
		msg, added, err := s.repo.AddMessage(ctx, in.TenantID, domain.Message{
			ConversationID: conv.ID,
			Sender:         kernel.SenderCustomer,
			Text:           text,
			TgMessageID:    in.TgMessageID,
			Attachment:     in.Attachment,
			CreatedAt:      sentAt,
		})
		if err != nil || !added {
			return err
		}
		s.events.Publish(ctx, messageCreated(in.TenantID, msg))
		if late {
			return nil
		} // Keep the message in the desk without replaying a stale action.
		prepared := false
		if voiceReply.Text == "" && (s.support == nil || !s.support.Command(msg.Text)) {
			prepared, err = s.prepareReturn(ctx, conv, msg, lastPrompt)
			if err != nil {
				return err
			}
		}
		if !prepared && s.support != nil && !msg.Attachment {
			reply := voiceReply
			if reply.Text == "" {
				if err := s.support.IncomingLanguage(ctx, supportChat(conv), msg.ID, msg.Text); err != nil {
					return err
				}
				reply, err = s.support.Handle(ctx, supportChat(conv), msg.Text)
				if err != nil {
					return err
				}
			}
			if reply.Text != "" {
				buttons, err := json.Marshal(reply.Buttons)
				if err != nil {
					return err
				}
				keyboard := "support:" + string(buttons)
				if reply.Lookup != "" {
					if in.ChatID <= 0 || in.ChatID != in.Customer.TgUserID || conv.ChatID != in.ChatID {
						return nil
					}
					keyboard = "lookup:" + reply.Lookup
				}
				if err := s.repo.SaveReturnPrompt(ctx, conv, domain.ReturnPrompt{MessageID: msg.ID, Body: reply.Text, Keyboard: keyboard}); err != nil {
					return err
				}
				if reply.Handoff && conv.BotReplies() {
					if err := s.changeEpisodeStatus(ctx, conv, kernel.StatusWaitingOperator, uuid.NullUUID{}, reply.Text, reply.EpisodeID); err != nil {
						return err
					}
				}
				prepared = true
			}
		}
		if !prepared && !s.canReply(conv, msg) {
			return nil
		}
		task := ReplyTask{TenantID: in.TenantID, ConversationID: conv.ID, MessageID: msg.ID}
		if prepared {
			if err := s.repo.FinishQuestions(ctx, conv.TenantID, conv.ID, nil); err != nil {
				return err
			}
			queued = task
		} else if isQuestion(msg) {
			if err := s.repo.QueueQuestion(ctx, conv.TenantID, conv.ID, msg.ID, in.QuotedAnswer); err != nil {
				return err
			}
			queued = task
		} else if msg.Command() == "/operator" && conv.BotReplies() {
			if err := s.repo.FinishQuestions(ctx, conv.TenantID, conv.ID, nil); err != nil {
				return err
			}
			queued = task
		}
		return s.replies.ScheduleReply(ctx, task)
	})
	if err == nil && queued.MessageID != 0 {
		s.turns.notify(queued)
	}
	return err
}

// ---------- ответ бота (из фоновой задачи) ----------

// Reply отвечает клиенту на сообщение: на /start — приветствием, иначе —
// ответом AnswerProvider. Если диалог за это время забрал оператор, бот молчит.
// Ошибки с ErrPermanent повторять нельзя, остальные — можно.
func (s *Service) Reply(ctx context.Context, t ReplyTask) error {
	return s.reply(ctx, t, true)
}

// ReplyLegacy finishes jobs created by the previous binary before pending replies existed.
func (s *Service) ReplyLegacy(ctx context.Context, t ReplyTask) error { return s.reply(ctx, t, false) }

func (s *Service) reply(ctx context.Context, t ReplyTask, grouped bool) error {
	conv, err := s.repo.GetConversation(ctx, t.TenantID, t.ConversationID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil // диалог удалён вместе с ботом
	}
	if err != nil {
		return err
	}
	question, err := s.repo.GetMessage(ctx, t.TenantID, t.ConversationID, t.MessageID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}

	prompt, err := s.repo.CurrentReturnPrompt(ctx, conv)
	if err != nil {
		return err
	}
	formReply := prompt.MessageID == question.ID
	if prompt.MessageID > question.ID || (formReply && prompt.Delivered) {
		return nil
	}
	if !formReply && !s.canReply(conv, question) {
		return nil
	}

	if grouped && !formReply && isQuestion(question) {
		return s.replyTurn(ctx, conv)
	}
	if recovered, err := s.recoverDelivery(ctx, conv, question.ID); recovered || err != nil {
		return err
	}
	command := question.Command()
	if command == "" {
		command = courtesy(question.Text)
	}
	var greeting string
	var answer Answer
	switch {
	case formReply:
		// The incoming transaction already advanced the form and stored its reply.
	case command == domain.StartCommand && conv.BotReplies():
		greeting, err = s.bots.Greeting(ctx, conv.TenantID, conv.BotID)
	case command != "":
		// Command responses are calculated below using the locked conversation.
	case question.Attachment && strings.HasPrefix(question.Text, domain.AttachmentLabel):
		answer.Text = domain.AttachmentText
	default:
		answer, err = s.answerQuestion(ctx, conv, question)
	}
	if err != nil {
		return err
	}

	var deliveryErr error
	sentCount := 0
	armed := false
	err = s.tx.Do(ctx, func(ctx context.Context) error {
		current, err := s.repo.LockConversation(ctx, t.TenantID, t.ConversationID)
		if errors.Is(err, domain.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		prompt, err := s.repo.CurrentReturnPrompt(ctx, current)
		if err != nil {
			return err
		}
		formReply := prompt.MessageID == question.ID
		if prompt.MessageID > question.ID || (formReply && prompt.Delivered) {
			return nil
		}
		if !formReply && !s.canReply(current, question) {
			return nil
		}
		if current.Status == kernel.StatusClosed && prompt.Keyboard != domain.ReturnSubmitted {
			return nil
		}
		presentation := channel.Presentation{}
		response := commandReply{text: answer.Text}
		switch {
		case formReply:
			if !current.BotReplies() && (prompt.Keyboard == domain.ReturnOrder || prompt.Keyboard == domain.ReturnReason || prompt.Keyboard == domain.ReturnReview) {
				return nil
			}
			response.text = prompt.Body
			if hash, ok := strings.CutPrefix(prompt.Keyboard, "lookup:"); ok {
				if s.support == nil || !current.BotReplies() || current.Demo {
					return nil
				}
				value, err := s.support.ResolveLookup(ctx, supportChat(current), question.Text, hash)
				if err != nil {
					return err
				}
				response.text = value
			}
			presentation = s.returnKeyboard(current, prompt.Keyboard)
			if encoded, ok := strings.CutPrefix(prompt.Keyboard, "support:"); ok {
				var buttons [][]string
				if err := json.Unmarshal([]byte(encoded), &buttons); err != nil {
					return err
				}
				if len(buttons) > 0 {
					presentation = channel.SupportButtons(buttons)
				}
			}
		case command != "":
			response = s.commandResponse(current, command, greeting)
			status := current.Status
			if response.nextStatus != "" {
				status = response.nextStatus
			}
			presentation = s.keyboard(status, response.showTopics)
			presentation.Sections = response.sections
			presentation.WelcomePhoto = command == domain.StartCommand && current.BotReplies()
		case answer.Handoff:
			if s.support != nil {
				if err := s.support.Gap(ctx, supportChat(current), question.ID, question.Text, answer.Reason); err != nil {
					return err
				}
			}
			response.text += "\n\n" + reference(current)
			response.nextStatus = kernel.StatusWaitingOperator
			response.statusNote = "Диалог передан специалисту."
			presentation = s.keyboard(response.nextStatus, false)
		}
		presentation.ReplyTo = question.TgMessageID
		if strings.TrimSpace(response.text) == "" {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		state, err := s.repo.BeginDelivery(ctx, conv.TenantID, conv.ID, question.ID)
		if err != nil {
			return err
		}
		if state == domain.DeliveryCompleted {
			return nil
		}
		if state == domain.DeliveryUncertain {
			deliveryErr = ErrPermanent
			return s.resolveDelivery(ctx, current, question.ID)
		}
		armed = true
		messages, sendErr := s.deliver(ctx, current, kernel.SenderBot, uuid.NullUUID{}, response.text, answer.Sources, presentation, &sentCount)
		deliveryErr = sendErr
		if sendErr != nil {
			if sentCount == 0 && len(messages) == 0 && confirmedNotSent(sendErr) && !errors.Is(sendErr, domain.ErrChatUnavailable) {
				return s.repo.FinishDelivery(ctx, conv.TenantID, conv.ID, question.ID, false)
			}
			if !errors.Is(sendErr, domain.ErrChatUnavailable) {
				return s.resolveDelivery(ctx, current, question.ID)
			}
		}
		if formReply && sendErr == nil {
			if err := s.repo.MarkReturnPromptDelivered(ctx, current, question.ID); err != nil {
				return err
			}
		}
		if response.nextStatus != "" {
			if err := s.changeStatus(ctx, current, response.nextStatus, uuid.NullUUID{}, response.statusNote); err != nil {
				return err
			}
		}
		return s.repo.FinishDelivery(ctx, conv.TenantID, conv.ID, question.ID, true)
	})
	if armed && err != nil {
		return fmt.Errorf("Telegram delivery requires reconciliation: %v", err)
	}
	if deliveryErr != nil {
		if sentCount == 0 && confirmedNotSent(deliveryErr) && !errors.Is(deliveryErr, domain.ErrChatUnavailable) {
			return deliveryErr
		}
		return fmt.Errorf("%w: %w", ErrPermanent, deliveryErr)
	}
	return err
}

func (s *Service) answerQuestion(ctx context.Context, conv domain.Conversation, question domain.Message) (Answer, error) {
	history, err := s.repo.ListMessages(ctx, conv.TenantID, conv.ID, question.ID, 8)
	if err != nil {
		return Answer{}, err
	}
	if question.QuotedAnswer != "" {
		history = append(history, domain.Message{Sender: kernel.SenderBot, Text: question.QuotedAnswer})
	}
	start := time.Now()
	stopTyping := s.typingWhile(ctx, conv)
	defer stopTyping()
	answer, err := s.answers.Answer(ctx, AnswerRequest{
		TenantID: conv.TenantID, BotID: conv.BotID, ConversationID: conv.ID,
		MessageIDs: []int64{question.ID}, Question: s.expandQuestion(question.Text), History: history,
	})
	slog.InfoContext(ctx, "ответ RAG", "bot_id", conv.BotID, "duration_ms", time.Since(start).Milliseconds(),
		"handoff", answer.Handoff, "reason", answer.Reason, "failed", err != nil)
	return answer, err
}

func (s *Service) typingWhile(ctx context.Context, conv domain.Conversation) context.CancelFunc {
	if conv.Demo {
		return func() {}
	}
	typingCtx, stop := context.WithCancel(ctx)
	s.sender.Typing(typingCtx, conv.BotID, conv.ChatID)
	go func() {
		ticker := time.NewTicker(4 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-typingCtx.Done():
				return
			case <-ticker.C:
				s.sender.Typing(typingCtx, conv.BotID, conv.ChatID)
			}
		}
	}()
	return stop
}

func (s *Service) deliver(ctx context.Context, conv domain.Conversation, sender kernel.Sender, user uuid.NullUUID, text string, sources []kernel.Source, presentation channel.Presentation, sent *int) ([]domain.Message, error) {
	messages := make([]domain.Message, 0, 1)
	for _, part := range domain.SplitText(text) {
		var id int64
		if !conv.Demo {
			telegramID, err := s.sender.Send(ctx, conv.BotID, conv.ChatID, part, presentation)
			if err != nil {
				return messages, err
			}
			id = telegramID
			*sent = *sent + 1
		}
		presentation = channel.Presentation{}
		if sender == kernel.SenderBot && strings.HasPrefix(part, kernel.LookupPrefix) {
			part = "[Личный ответ отправлен клиенту]"
		}
		msg, _, err := s.repo.AddMessage(ctx, conv.TenantID, domain.Message{
			ConversationID: conv.ID, Sender: sender, UserID: user, Text: part,
			TgMessageID: id, CreatedAt: s.now(), Sources: sources,
		})
		if err != nil {
			return messages, fmt.Errorf("%w: исходящее сообщение не удалось сохранить: %w", ErrPermanent, err)
		}
		messages = append(messages, msg)
		s.events.Publish(ctx, messageCreated(conv.TenantID, msg))
	}
	return messages, nil
}

func messageCreated(tenantID uuid.UUID, m domain.Message) kernel.MessageCreated {
	return kernel.MessageCreated{
		TenantID:       tenantID,
		ConversationID: m.ConversationID,
		MessageID:      m.ID,
		Sender:         m.Sender,
		UserID:         m.UserID,
		Text:           m.Text,
		Sources:        m.Sources,
		CreatedAt:      m.CreatedAt,
	}
}

func supportChat(c domain.Conversation) kernel.SupportChat {
	return kernel.SupportChat{TenantID: c.TenantID, BotID: c.BotID, CustomerID: c.CustomerID, ConversationID: c.ID, ChatID: c.ChatID, Status: c.Status}
}
