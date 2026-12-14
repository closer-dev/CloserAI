// Package tgapi — клиент Telegram Bot API для контекста telegram:
// getUpdates, deleteWebhook, sendMessage, sendChatAction и перевод апдейтов
// Bot API (go-telegram/bot/models) в доменные.
//
// Запросы делаются напрямую через net/http: для polling нужен контроль над
// offset (сдвигаем его только после успешной обработки апдейта), которого
// нет у go-telegram/bot.
//
// Токен есть в URL каждого запроса и не должен попасть в логи: ошибки
// транспорта проходят через clean, цепочка ошибок при этом рвётся.
package tgapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/go-telegram/bot/models"

	"closerai/internal/kernel/channel"
	"closerai/internal/telegram/app"
	"closerai/internal/telegram/domain"
)

const (
	DefaultServerURL = "https://api.telegram.org"
	requestTimeout   = 15 * time.Second
	maxResponseSize  = 8 << 20
)

type Client struct {
	serverURL string
	http      *http.Client // таймаут задаётся контекстом запроса
}

func NewClient(serverURL string) *Client {
	if serverURL == "" {
		serverURL = DefaultServerURL
	}
	return &Client{serverURL: strings.TrimRight(serverURL, "/"), http: &http.Client{}}
}

var _ app.API = (*Client)(nil)

// APIError — Telegram ответил ok=false.
type APIError struct {
	Code        int
	Description string
	RetryAfter  int // секунд, для 429
}

func (e *APIError) Error() string {
	return fmt.Sprintf("telegram api: %d %s", e.Code, e.Description)
}

type response struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	ErrorCode   int             `json:"error_code"`
	Description string          `json:"description"`
	Parameters  struct {
		RetryAfter int `json:"retry_after"`
	} `json:"parameters"`
}

// call выполняет метод Bot API. timeout — предел на весь запрос.
func (c *Client) call(ctx context.Context, token, method string, params, result any, timeout time.Duration) error {
	body, err := json.Marshal(params)
	if err != nil {
		return fmt.Errorf("telegram: %s: encode: %w", method, err)
	}
	return c.callBody(ctx, token, method, "application/json", bytes.NewReader(body), result, timeout)
}

func (c *Client) callBody(ctx context.Context, token, method, contentType string, body io.Reader, result any, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.serverURL+"/bot"+token+"/"+method, body)
	if err != nil {
		return fmt.Errorf("telegram: %s: %v", method, clean(err, token))
	}
	req.Header.Set("Content-Type", contentType)

	resp, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return context.Canceled
		}
		return fmt.Errorf("%w: %s: %v", domain.ErrTelegramUnavailable, method, clean(err, token))
	}
	defer resp.Body.Close()

	var r response
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseSize)).Decode(&r); err != nil {
		return fmt.Errorf("%w: %s: HTTP %d, ответ не разобран: %v",
			domain.ErrTelegramUnavailable, method, resp.StatusCode, clean(err, token))
	}
	if !r.OK {
		code := r.ErrorCode
		if code == 0 {
			code = resp.StatusCode
		}
		return &APIError{Code: code, Description: strings.ReplaceAll(r.Description, token, "[REDACTED]"), RetryAfter: r.Parameters.RetryAfter}
	}
	if result != nil {
		if err := json.Unmarshal(r.Result, result); err != nil {
			return fmt.Errorf("telegram: %s: decode result: %w", method, err)
		}
	}
	return nil
}

// ---------- отправка ----------

func (c *Client) SendMessage(ctx context.Context, token string, chatID int64, text string, presentation ...channel.Presentation) (int64, error) {
	var msg struct {
		ID int64 `json:"message_id"`
	}
	params := map[string]any{
		"chat_id":              chatID,
		"text":                 text,
		"link_preview_options": map[string]any{"is_disabled": true},
	}
	if len(presentation) != 0 {
		opts := presentation[0]
		if len(opts.Keyboard) != 0 {
			rows := make([][]any, 0, len(opts.Keyboard))
			for _, row := range opts.Keyboard {
				buttons := make([]any, 0, len(row))
				for _, label := range row {
					if style := opts.Styles[label]; style != "" {
						buttons = append(buttons, map[string]string{"text": label, "style": string(style)})
					} else {
						buttons = append(buttons, label)
					}
				}
				rows = append(rows, buttons)
			}
			params["reply_markup"] = map[string]any{
				"keyboard": rows, "resize_keyboard": true,
				"input_field_placeholder": "Напишите вопрос…",
			}
		}
		if len(opts.Actions) != 0 {
			rows := make([][]map[string]string, 0, len(opts.Actions))
			for _, row := range opts.Actions {
				buttons := make([]map[string]string, 0, len(row))
				for _, action := range row {
					button := map[string]string{"text": action.Label}
					if action.Style != "" {
						button["style"] = string(action.Style)
					}
					if action.Callback != "" {
						button["callback_data"] = action.Callback
					} else if action.InlineQuery != nil {
						button["switch_inline_query"] = *action.InlineQuery
					} else {
						button["url"] = action.URL
					}
					buttons = append(buttons, button)
				}
				rows = append(rows, buttons)
			}
			params["reply_markup"] = map[string]any{"inline_keyboard": rows}
		}
		if opts.ReplyTo > 0 {
			params["reply_parameters"] = map[string]any{"message_id": opts.ReplyTo, "allow_sending_without_reply": true}
		}
		if opts.ThreadID > 0 {
			params["message_thread_id"] = opts.ThreadID
		}
		if formatted, ok := formatHTML(text, opts.Sections); ok {
			params["text"] = formatted
			params["parse_mode"] = "HTML"
		} else if heading, _, hasBody := strings.Cut(text, "\n"); opts.BoldHeading && hasBody && heading != "" {
			params["entities"] = []map[string]any{{
				"type": "bold", "offset": 0, "length": len(utf16.Encode([]rune(heading))),
			}}
		}
	}
	if len(presentation) > 0 && presentation[0].WelcomePhoto && len(utf16.Encode([]rune(text))) <= 1024 {
		err := c.welcomePhoto(ctx, token, params, &msg)
		var apiErr *APIError
		if err == nil {
			if msg.ID <= 0 {
				return 0, fmt.Errorf("%w: sendPhoto: missing message id", domain.ErrTelegramUnavailable)
			}
			return msg.ID, nil
		}
		if !errors.As(err, &apiErr) || !(apiErr.Code == 400 || (apiErr.Code == 403 && strings.Contains(strings.ToLower(apiErr.Description), "media"))) {
			return 0, classify(err)
		}
	}
	err := c.call(ctx, token, "sendMessage", params, &msg, requestTimeout)
	if err != nil {
		return 0, classify(err)
	}
	if msg.ID <= 0 {
		return 0, fmt.Errorf("%w: sendMessage: missing message id", domain.ErrTelegramUnavailable)
	}
	return msg.ID, nil
}

func (c *Client) SendTyping(ctx context.Context, token string, chatID int64) error {
	err := c.call(ctx, token, "sendChatAction", map[string]any{"chat_id": chatID, "action": "typing"}, nil, requestTimeout)
	return classify(err)
}

// classify переводит ответ Telegram в доменные ошибки отправки.
func classify(err error) error {
	var ae *APIError
	if !errors.As(err, &ae) {
		return err // nil, сеть (уже ErrTelegramUnavailable) или отмена
	}
	desc := strings.ToLower(ae.Description)
	switch {
	case ae.Code == http.StatusForbidden, // бот заблокирован, клиент удалён
		ae.Code == http.StatusBadRequest && strings.Contains(desc, "chat not found"):
		return fmt.Errorf("%w: %v", domain.ErrChatUnavailable, ae)
	case ae.Code == http.StatusUnauthorized, ae.Code == http.StatusNotFound: // токен отозван
		return fmt.Errorf("%w: %v", domain.ErrBotUnavailable, ae)
	case ae.Code == http.StatusTooManyRequests:
		return fmt.Errorf("%w: %w", domain.ErrTelegramUnavailable, &channel.RateLimit{
			After: time.Duration(max(ae.RetryAfter, 1)) * time.Second,
		})
	case ae.Code >= 500:
		return &channel.NotSent{Err: fmt.Errorf("%w: %v", domain.ErrTelegramUnavailable, ae)}
	}
	return ae
}

// ---------- приём (polling) ----------

// GetUpdates — long polling: ждёт апдейты до wait. Апдейты, которые не
// удалось разобрать, возвращаются только с ID (их пропустят, сдвинув offset).
func (c *Client) GetUpdates(ctx context.Context, token string, offset int64, wait time.Duration) ([]domain.Update, error) {
	var raw []json.RawMessage
	err := c.call(ctx, token, "getUpdates", map[string]any{
		"offset":          offset,
		"timeout":         int(wait.Seconds()),
		"allowed_updates": []string{"message", "inline_query", "guest_message", "callback_query"},
	}, &raw, wait+requestTimeout)
	if err != nil {
		return nil, err
	}
	out := make([]domain.Update, 0, len(raw))
	for _, r := range raw {
		var u models.Update
		if err := json.Unmarshal(r, &u); err != nil {
			var head struct {
				ID int64 `json:"update_id"`
			}
			_ = json.Unmarshal(r, &head)
			u = models.Update{ID: head.ID}
		}
		out = append(out, ToDomain(&u))
	}
	return out, nil
}

// DeleteWebhook снимает вебхук: пока он стоит, getUpdates отвечает 409.
// Накопившиеся апдейты не сбрасываются.
func (c *Client) DeleteWebhook(ctx context.Context, token string) error {
	return c.call(ctx, token, "deleteWebhook", map[string]any{}, nil, requestTimeout)
}

// ToDomain переводит апдейт Bot API в доменный.
func ToDomain(u *models.Update) domain.Update {
	out := domain.Update{ID: u.ID}
	if q := u.CallbackQuery; q != nil && !q.From.IsBot && u.ID >= 0 {
		m := q.Message.Message
		cmd, _, ok := channel.SupportCallback(q.Data)
		if ok && m != nil && m.Chat.Type == "private" && m.Chat.ID == q.From.ID && q.From.ID > 0 {
			out.CallbackID = q.ID
			out.Message = &domain.Message{ID: -u.ID - 1, ChatID: m.Chat.ID, ChatType: domain.ChatPrivate,
				From: &domain.User{ID: q.From.ID, Username: q.From.Username, FirstName: q.From.FirstName, LastName: q.From.LastName}, Text: cmd}
			return out
		}
	}
	if q := u.InlineQuery; q != nil && !q.From.IsBot {
		out.Inline = &domain.InlineQuery{ID: q.ID, Text: q.Query}
	}
	if m := u.GuestMessage; m != nil && m.From != nil && !m.From.IsBot {
		out.Guest = &domain.InlineQuery{ID: m.GuestQueryID, Text: m.Text}
	}
	m := u.Message
	if m == nil {
		return out
	}
	text := m.Text
	if text == "" {
		text = m.Caption
	}
	dm := &domain.Message{
		ID:       int64(m.ID),
		ChatID:   m.Chat.ID,
		ChatType: domain.ChatType(m.Chat.Type),
		Text:     text,
		Date:     time.Unix(int64(m.Date), 0),
		Attachment: m.Text == "" && (m.Photo != nil || m.Sticker != nil || m.Voice != nil || m.Audio != nil ||
			m.Video != nil || m.VideoNote != nil || m.Document != nil || m.Animation != nil ||
			m.Contact != nil || m.Location != nil),
	}
	if m.IsTopicMessage {
		dm.ThreadID = int64(m.MessageThreadID)
	}
	if voice := m.Voice; voice != nil {
		dm.Voice = &domain.File{ID: voice.FileID, Name: "voice.ogg", Size: voice.FileSize}
		dm.VoiceSeconds = voice.Duration
	}
	if doc := m.Document; doc != nil {
		dm.Document = &domain.File{ID: doc.FileID, Name: doc.FileName, Size: doc.FileSize}
	}
	if reply := m.ReplyToMessage; reply != nil && reply.From != nil && reply.From.IsBot {
		dm.ReplyToBotID = reply.From.ID
		dm.ReplyText = reply.Text
	}
	if m.From != nil {
		dm.From = &domain.User{
			ID: m.From.ID, IsBot: m.From.IsBot, Username: m.From.Username,
			FirstName: m.From.FirstName, LastName: m.From.LastName,
		}
	}
	out.Message = dm
	return out
}

// clean убирает токен из текста ошибки и рвёт цепочку ошибок.
func clean(err error, token string) error {
	if err == nil {
		return nil
	}
	return errors.New(strings.ReplaceAll(err.Error(), token, "<token>"))
}

// SetupSupportProfile configures the command menu and profile for a local test bot.
func (c *Client) SetupSupportProfile(ctx context.Context, token string) error {
	methods := []struct {
		name   string
		params map[string]any
	}{
		{"setMyName", map[string]any{"name": SupportName}},
		{"setMySettings", map[string]any{
			"supports_inline_queries": true, "inline_query_placeholder": "Напишите вопрос по базе знаний…",
			"can_join_groups": true, "supports_guest_queries": true,
		}},
		{"setMyCommands", map[string]any{"commands": SupportCommands}},
		{"setMyCommands", map[string]any{
			"scope":    map[string]string{"type": "all_group_chats"},
			"commands": []map[string]string{{"command": "ask", "description": "Задать вопрос по базе знаний"}},
		}},
		{"setMyShortDescription", map[string]any{"short_description": SupportShortDescription}},
		{"setMyDescription", map[string]any{"description": SupportDescription}},
	}
	for _, method := range methods {
		if err := c.call(ctx, token, method.name, method.params, nil, requestTimeout); err != nil {
			return classify(err)
		}
	}
	return nil
}

func (c *Client) Acknowledge(ctx context.Context, token, id string) error {
	return c.call(ctx, token, "answerCallbackQuery", map[string]any{"callback_query_id": id}, nil, requestTimeout)
}
