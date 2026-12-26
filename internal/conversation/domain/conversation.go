// Package domain — доменная модель контекста conversation: клиенты бота,
// диалоги и сообщения. Не зависит от HTTP, БД и Telegram.
package domain

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"closerai/internal/kernel"
)

var (
	ErrTranslation = errors.New("перевод недоступен, сообщение не отправлено")
	ErrNotFound    = errors.New("conversation: not found")
	ErrConflict    = errors.New("диалог уже взят или сменил статус")
	ErrForbidden   = errors.New("диалог ведёт другой сотрудник")
	ErrInvalidText = errors.New("напишите сообщение длиной до 16000 символов")
	// ErrChatUnavailable — написать клиенту нельзя и повтор не поможет
	// (клиент заблокировал бота, чат удалён).
	ErrChatUnavailable = errors.New("conversation: chat unavailable")
)

type DeliveryState string

type DeliveryAttempt struct {
	TenantID, ConversationID uuid.UUID
	MessageID                int64
}

const (
	DeliveryNew       DeliveryState = "new"
	DeliveryCompleted DeliveryState = "completed"
	DeliveryUncertain DeliveryState = "uncertain"
)

// MaxTextLen — предел длины сообщения в Telegram (символов).
const MaxTextLen = 4096

// StartCommand — первое сообщение клиента боту; в ответ уходит приветствие.
const StartCommand = "/start"

// DefaultGreeting — приветствие, если владелец не задал своё.
const DefaultGreeting = "👋 CloserAI · Поддержка\n\nНапишите вопрос, пришлите документ или выберите действие ниже. В меню «Использовать в чате» есть быстрый переход в группу или инлайн-поиск."
const HelpText = "💬 Как получить помощь\n\n• Напишите вопрос или откройте /faq.\n• Проверьте статус обращения через /status.\n• Позовите специалиста через /operator. Пока ждёте, вызов можно отменить командой /cancel."
const AttachmentText = "Напишите вопрос текстом. Если он по документу, прикрепите PDF, TXT, MD или DOCX как файл. Позвать специалиста можно через /operator."
const AttachmentLabel = "[Вложение]"

const (
	ButtonMenu     = "🏠 Меню"
	ButtonFAQ      = "📚 Частые вопросы"
	ButtonStatus   = "📌 Статус"
	ButtonOperator = "👤 Специалист"
	ButtonCancel   = "✖️ Отменить вызов"
)

// Customer — клиент компании в Telegram (общий для всех её ботов).
type Customer struct {
	ID        uuid.UUID
	TenantID  uuid.UUID
	TgUserID  int64
	Username  string
	FirstName string
	LastName  string
}

// Conversation — корень агрегата: переписка клиента с ботом компании.
// У пары (бот, клиент) одновременно не больше одного незакрытого диалога.
type Conversation struct {
	ID             uuid.UUID                 `json:"id"`
	TenantID       uuid.UUID                 `json:"tenant_id"`
	BotID          uuid.UUID                 `json:"bot_id"`
	CustomerID     uuid.UUID                 `json:"customer_id"`
	ChatID         int64                     `json:"-"` // куда отправлять ответы (личный чат = tg id клиента)
	Site           bool                      `json:"site,omitempty"`
	Demo           bool                      `json:"demo,omitempty"` // синтетический клиент с отрицательным идентификатором
	Status         kernel.ConversationStatus `json:"status"`
	AssignedUserID uuid.NullUUID             `json:"assigned_user_id"`
	LastMessageAt  time.Time                 `json:"last_message_at"`
	CreatedAt      time.Time                 `json:"created_at"`
	ClosedAt       *time.Time                `json:"closed_at"`
}

// BotReplies — отвечает ли в диалоге бот. Если диалог у оператора или ждёт
// его, бот молчит: сообщения клиента просто появляются в панели.
func (c Conversation) BotReplies() bool { return c.Status == kernel.StatusBot }

// Message — сообщение в диалоге.
type Message struct {
	QuotedAnswer   string          `json:"-"`
	ID             int64           `json:"id"`
	ConversationID uuid.UUID       `json:"conversation_id"`
	Sender         kernel.Sender   `json:"sender"`
	UserID         uuid.NullUUID   `json:"user_id"` // оператор, если Sender == SenderOperator
	Text           string          `json:"text"`
	TgMessageID    int64           `json:"telegram_message_id"` // 0 — сообщение не из Telegram / ещё не отправлено
	CreatedAt      time.Time       `json:"created_at"`
	Sources        []kernel.Source `json:"sources,omitempty"`
	Attachment     bool            `json:"attachment,omitempty"`
}

// IsStart — клиент открыл бота (/start, в том числе с параметром deep link).
func (m Message) IsStart() bool {
	return m.Command() == StartCommand
}

func (m Message) Command() string {
	switch m.Text {
	case ButtonMenu:
		return "/menu"
	case ButtonFAQ:
		return "/faq"
	case ButtonStatus:
		return "/status"
	case ButtonOperator:
		return "/operator"
	case ButtonCancel:
		return "/cancel"
	}
	fields := strings.Fields(m.Text)
	if len(fields) == 0 || !strings.HasPrefix(fields[0], "/") {
		return ""
	}
	command, _, _ := strings.Cut(fields[0], "@")
	return command
}

// Greeting возвращает приветствие бота или стандартное, если оно не задано.
func Greeting(configured string) string {
	if g := strings.TrimSpace(configured); g != "" {
		return g
	}
	return DefaultGreeting
}

// Truncate обрезает текст до лимита Telegram, не разрывая символы.
func Truncate(text string) string {
	if utf8.RuneCountInString(text) <= MaxTextLen {
		return text
	}
	r := []rune(text)
	return string(r[:MaxTextLen-1]) + "…"
}

// Repository — порт хранения. Методы с tenantID видят только данные этой
// компании. Работают в транзакции из ctx, если она открыта.
type Repository interface {
	UncertainDeliveries(context.Context) ([]DeliveryAttempt, error)
	OrphanQuestions(context.Context) ([]DeliveryAttempt, error)
	ResolveDelivery(context.Context, uuid.UUID, uuid.UUID, int64) error
	Delivery(context.Context, uuid.UUID, uuid.UUID, int64) (DeliveryState, error)
	BeginDelivery(context.Context, uuid.UUID, uuid.UUID, int64) (DeliveryState, error)
	FinishDelivery(context.Context, uuid.UUID, uuid.UUID, int64, bool) error
	CurrentReturn(context.Context, Conversation) (ReturnRequest, error)
	LastSubmittedReturn(context.Context, Conversation) (ReturnRequest, error)
	SaveReturn(context.Context, Conversation, ReturnRequest) error
	DropReturnDraft(context.Context, Conversation) error
	SaveReturnPrompt(context.Context, Conversation, ReturnPrompt) error
	CurrentReturnPrompt(context.Context, Conversation) (ReturnPrompt, error)
	MarkReturnPromptDelivered(context.Context, Conversation, int64) error
	// UpsertCustomer создаёт клиента или обновляет его профиль.
	UpsertCustomer(ctx context.Context, c Customer) (Customer, error)
	// OpenConversation возвращает незакрытый диалог клиента с ботом, создавая
	// его при необходимости, и блокирует его до конца транзакции.
	OpenConversation(ctx context.Context, tenantID, botID, customerID uuid.UUID) (Conversation, error)
	GetConversation(ctx context.Context, tenantID, id uuid.UUID) (Conversation, error)
	// AddMessage сохраняет сообщение и сдвигает last_message_at диалога.
	// added == false — сообщение с таким TgMessageID в диалоге уже есть
	// (Telegram прислал апдейт повторно).
	AddMessage(ctx context.Context, tenantID uuid.UUID, m Message) (saved Message, added bool, err error)
	QueueQuestion(context.Context, uuid.UUID, uuid.UUID, int64, string) error
	Pending(context.Context, uuid.UUID, uuid.UUID, int) ([]Message, error)
	FinishQuestions(context.Context, uuid.UUID, uuid.UUID, []int64) error
	GetMessage(ctx context.Context, tenantID, conversationID uuid.UUID, id int64) (Message, error)
	ReceiveTelegram(ctx context.Context, tenantID, botID uuid.UUID, chatID, messageID int64) (bool, error)
	LockConversation(ctx context.Context, tenantID, id uuid.UUID) (Conversation, error)
	ListConversations(context.Context, uuid.UUID, Filter) ([]Summary, error)
	CountConversationsByStatus(context.Context, uuid.UUID, uuid.NullUUID) (map[kernel.ConversationStatus]int64, error)
	ListMessages(context.Context, uuid.UUID, uuid.UUID, int64, int32) ([]Message, error)
	TakeConversation(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) (bool, error)
	SetStatus(context.Context, Conversation, kernel.ConversationStatus, time.Time) (bool, error)
	ListInactive(context.Context, time.Time) ([]Key, error)
}

type Filter struct {
	Status        kernel.ConversationStatus
	BotID         uuid.NullUUID
	Query         string
	Offset, Limit int32
}

type Summary struct {
	Conversation
	Username  string `json:"username"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
}

type Key struct{ TenantID, ID uuid.UUID }

// SplitText respects Telegram's limit without discarding the tail. It counts
// supplementary Unicode characters conservatively as two UTF-16 code units.
func SplitText(text string) []string {
	parts := make([]string, 0, 1)
	for len(text) > 0 {
		units, end, boundary := 0, len(text), 0
		for i, r := range text {
			width := 1
			if r > 0xffff {
				width = 2
			}
			if units+width > MaxTextLen {
				end = i
				if boundary > 0 {
					end = boundary
				}
				break
			}
			units += width
			if units >= MaxTextLen/2 && (r == '\n' || r == ' ') {
				boundary = i + 1
			}
		}
		part := strings.TrimSpace(text[:end])
		if part != "" {
			parts = append(parts, part)
		}
		text = text[end:]
	}
	return parts
}
