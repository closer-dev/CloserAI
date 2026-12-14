package app

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"closerai/internal/telegram/domain"
)

// InlineSearch retrieves only material the tenant has published for use outside
// a private bot conversation.
type InlineSearch interface {
	Articles(context.Context, uuid.UUID, uuid.UUID, string) ([]domain.InlineArticle, error)
}

type queryAPI interface {
	AnswerInline(context.Context, string, string, []domain.InlineArticle) error
	AnswerGuest(context.Context, string, string, domain.InlineArticle) error
}

func (s *Service) answerQuery(ctx context.Context, creds domain.Credentials, q domain.InlineQuery, guest bool) {
	if s.inline == nil || q.ID == "" {
		return
	}
	api, ok := s.api.(queryAPI)
	if !ok {
		return
	}

	queryCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var articles []domain.InlineArticle
	if question := strings.TrimSpace(q.Text); question != "" {
		var err error
		articles, err = s.inline.Articles(queryCtx, creds.TenantID, creds.BotID, question)
		if err != nil {
			s.log.WarnContext(ctx, "telegram: поиск для быстрого ответа недоступен", "bot_id", creds.BotID, "err", err)
		}
	}
	if len(articles) == 0 {
		text := "В опубликованной базе ничего подходящего не нашлось. Попробуйте уточнить вопрос."
		if strings.TrimSpace(q.Text) == "" {
			text = "Напишите вопрос после имени бота, например «Сколько занимает доставка?»."
		}
		articles = []domain.InlineArticle{{ID: "help", Title: "💬 CloserAI · Уточните вопрос", Description: "Поиск по опубликованной базе знаний", Text: text}}
	}

	answerCtx, stop := context.WithTimeout(ctx, 4*time.Second)
	defer stop()
	var err error
	if guest {
		err = api.AnswerGuest(answerCtx, creds.Token, q.ID, articles[0])
	} else {
		err = api.AnswerInline(answerCtx, creds.Token, q.ID, articles)
	}
	if err != nil {
		// Interactive queries expire. Retrying them via getUpdates would delay
		// every newer query behind an older one.
		s.log.LogAttrs(ctx, slog.LevelDebug, "telegram: быстрый ответ не отправлен", slog.Any("err", err), slog.String("bot_id", creds.BotID.String()))
	}
}

func (s *Service) Download(ctx context.Context, botID uuid.UUID, fileID string, maxBytes int64) ([]byte, error) {
	creds, err := s.activeBot(ctx, botID)
	if err != nil {
		return nil, err
	}
	api, ok := s.api.(interface {
		DownloadFile(context.Context, string, string, int64) ([]byte, error)
	})
	if !ok {
		return nil, errors.New("telegram: file API unavailable")
	}
	return api.DownloadFile(ctx, creds.Token, fileID, maxBytes)
}

func (s *Service) SendDocuments(ctx context.Context, botID uuid.UUID, chatID, replyTo int64, files []domain.OutgoingFile, caption string) error {
	creds, err := s.activeBot(ctx, botID)
	if err != nil {
		return err
	}
	api, ok := s.api.(interface {
		SendDocuments(context.Context, string, int64, int64, []domain.OutgoingFile, string) error
	})
	if !ok {
		return errors.New("telegram: document album API unavailable")
	}
	return api.SendDocuments(ctx, creds.Token, chatID, replyTo, files, caption)
}
