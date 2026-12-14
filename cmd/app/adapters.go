package main

// Адаптеры между ограниченными контекстами. Каждый контекст объявляет свои
// порты в своих терминах, а здесь они связываются с публичными сервисами
// других контекстов: ни один контекст не импортирует пакеты другого.

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	botapp "closerai/internal/bot/app"
	botdomain "closerai/internal/bot/domain"
	convapp "closerai/internal/conversation/app"
	convdomain "closerai/internal/conversation/domain"
	"closerai/internal/kernel"
	"closerai/internal/kernel/channel"
	"closerai/internal/platform/limits"
	"closerai/internal/platform/llm"
	"closerai/internal/rag"
	"closerai/internal/support"
	tgapp "closerai/internal/telegram/app"
	tgdomain "closerai/internal/telegram/domain"
)

// ---------- telegram → bot: токены ботов ----------

type botDirectory struct{ bots *botapp.Service }

var _ tgapp.BotDirectory = botDirectory{}

func (d botDirectory) Credentials(ctx context.Context, id uuid.UUID) (tgdomain.Credentials, error) {
	c, err := d.bots.Credentials(ctx, id)
	if errors.Is(err, botdomain.ErrNotFound) {
		return tgdomain.Credentials{}, tgdomain.ErrBotNotFound
	}
	if err != nil {
		return tgdomain.Credentials{}, err
	}
	return tgCredentials(c), nil
}

func (d botDirectory) Active(ctx context.Context) ([]tgdomain.Credentials, error) {
	list, err := d.bots.ActiveCredentials(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]tgdomain.Credentials, len(list))
	for i, c := range list {
		out[i] = tgCredentials(c)
	}
	return out, nil
}

func tgCredentials(c botdomain.Credentials) tgdomain.Credentials {
	return tgdomain.Credentials{
		BotID: c.BotID, TenantID: c.TenantID, Token: c.Token, TgBotID: c.TgBotID, Username: c.Username,
		WebhookSecret: c.WebhookSecret, IsActive: c.IsActive,
	}
}

// ---------- telegram → conversation: входящие сообщения ----------

// inbox ссылается на сервис диалогов через указатель: telegram и
// conversation зависят друг от друга, поэтому одного из них ещё нет,
// когда собирается другой.
type inbox struct {
	conv     **convapp.Service
	features *telegramFeatures
}

var _ tgapp.Inbox = inbox{}

func (i inbox) Deliver(ctx context.Context, m tgdomain.Inbound) error {
	if m.Group {
		return i.features.group(ctx, m)
	}
	if action, argument := m.Message.PrivateAction(); action != "" {
		return i.features.personal(ctx, m, action, argument)
	}
	in := convapp.Incoming{
		QuotedAnswer: m.Message.ReplyText,
		TenantID:     m.TenantID,
		BotID:        m.BotID,
		Text:         m.Message.Text,
		Attachment:   m.Message.Attachment,
		ChatID:       m.Message.ChatID,
		TgMessageID:  m.Message.ID,
		SentAt:       m.Message.Date,
	}
	if voice := m.Message.Voice; voice != nil {
		in.Spoken = true
		in.Attachment = false
		in.Text = "[Голосовое сообщение]"
		switch {
		case i.features.speech.Endpoint == "":
			in.VoiceProblem = "Распознавание пока не подключено. Напишите вопрос текстом."
		case voice.Size > 8<<20 || m.Message.VoiceSeconds > 180:
			in.VoiceProblem = "Пришлите голосовое до 3 минут и 8 МБ или напишите текстом."
		default:
			transcript, err := i.features.support.CachedSpeech(ctx, m.BotID, m.Message.ChatID, m.Message.ID, func() (string, error) {
				audio, err := i.features.telegram.Download(ctx, m.BotID, voice.ID, 8<<20)
				if err != nil {
					return "", err
				}
				speech := i.features.speech
				op := llm.WithOperation(ctx, m.TenantID, m.BotID, llm.Speech, []int64{m.Message.ChatID, m.Message.ID})
				return i.features.journal.ObserveSpeech(op, speech.Model, func() (string, error) { return speech.Transcribe(ctx, audio) })
			})
			if errors.Is(err, support.ErrSpeechInProgress) {
				return err
			}
			in.Text = transcript
			if err != nil {
				in.Text = "[Голосовое сообщение]"
				in.VoiceProblem = "Не удалось разобрать голосовое. Пришлите его снова или напишите текстом."
			}
		}
	}
	if f := m.Message.From; f != nil {
		in.Customer = convapp.CustomerProfile{
			TgUserID: f.ID, Username: f.Username, FirstName: f.FirstName, LastName: f.LastName,
		}
	}
	return (*i.conv).HandleIncoming(ctx, in)
}

// ---------- conversation → telegram: отправка ----------

type sender struct{ tg *tgapp.Service }

var _ channel.Sender = sender{}

func (s sender) Typing(ctx context.Context, botID uuid.UUID, chatID int64) {
	s.tg.Typing(ctx, botID, chatID)
}

func (s sender) Send(ctx context.Context, botID uuid.UUID, chatID int64, text string, presentation channel.Presentation) (int64, error) {
	id, err := s.tg.Send(ctx, botID, chatID, text, presentation)
	if errors.Is(err, tgdomain.ErrChatUnavailable) || errors.Is(err, tgdomain.ErrBotUnavailable) {
		return 0, fmt.Errorf("%w: %w", convdomain.ErrChatUnavailable, err)
	}
	return id, err
}

// ---------- conversation → bot: настройки бота ----------

type botProfile struct{ bots *botapp.Service }

var _ convapp.BotProfile = botProfile{}

func (p botProfile) Greeting(ctx context.Context, tenantID, botID uuid.UUID) (string, error) {
	b, err := p.bots.Get(ctx, tenantID, botID)
	if err != nil {
		return "", err
	}
	return b.Settings.Greeting, nil
}

// ---------- conversation → rag: ответ бота ----------

type ragAnswers struct {
	service rag.Service
	bots    *botapp.Service
}

func (a ragAnswers) Answer(ctx context.Context, req convapp.AnswerRequest) (convapp.Answer, error) {
	request, err := a.request(ctx, req)
	if err != nil {
		return convapp.Answer{}, err
	}
	result, err := a.service.Answer(llm.WithOperation(ctx, req.TenantID, req.BotID, llm.Chat, req.MessageIDs), request)
	var limited *limits.Exceeded
	if errors.As(err, &limited) {
		return convapp.Answer{Text: rag.HandoffText, Handoff: true, Reason: "resource_limited"}, nil
	}
	return convapp.Answer{Text: result.Text, Sources: result.Sources, Handoff: result.Handoff, Reason: result.Reason, Detail: result.Detail}, err
}
func (a ragAnswers) AnswerSeries(ctx context.Context, req convapp.AnswerRequest, texts []string) ([]kernel.ReplyPart, error) {
	request, err := a.request(ctx, req)
	if err != nil {
		return nil, err
	}
	parts, err := a.service.AnswerSeries(llm.WithOperation(ctx, req.TenantID, req.BotID, llm.Series, req.MessageIDs), request, texts)
	var limited *limits.Exceeded
	if errors.As(err, &limited) {
		numbers := make([]int, len(texts))
		for i := range numbers {
			numbers[i] = i + 1
		}
		return []kernel.ReplyPart{{Messages: numbers, Text: rag.HandoffText, Handoff: true}}, nil
	}
	return parts, err
}
func (a ragAnswers) request(ctx context.Context, req convapp.AnswerRequest) (rag.Request, error) {
	b, err := a.bots.Get(ctx, req.TenantID, req.BotID)
	if err != nil {
		return rag.Request{}, err
	}
	history := make([]rag.Turn, 0, len(req.History))
	for _, message := range req.History {
		if message.Sender == kernel.SenderSystem || message.Command() != "" {
			continue
		}
		history = append(history, rag.Turn{Role: string(message.Sender), Text: message.Text})
	}
	return rag.Request{
		TenantID: req.TenantID, Scope: kernel.KnowledgeScope{Audience: req.BotID}, SystemPrompt: b.Settings.SystemPrompt, Threshold: float64(b.Settings.HandoffThreshold),
		Question: req.Question, History: history, Quotes: req.Quotes,
	}, nil
}
