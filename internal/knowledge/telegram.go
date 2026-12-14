package knowledge

import (
	"context"
	"errors"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"closerai/internal/knowledge/domain"
	"closerai/internal/knowledge/infra/parser"
	"closerai/internal/knowledge/infra/postgres/sqlcgen"
	"closerai/internal/platform/db"
)

const (
	MaxTelegramFileBytes = parser.MaxFileBytes
	telegramUserFiles    = 10
	telegramUserBytes    = 30 << 20
	telegramBotFiles     = 200
)

var ErrTelegramQuota = errors.New("knowledge: Telegram document quota exceeded")

type TelegramOwner struct {
	TenantID uuid.UUID
	BotID    uuid.UUID
	UserID   int64
}

func TelegramFilename(filename string, size int64) (string, error) {
	filename = path.Base(strings.ReplaceAll(strings.TrimSpace(filename), "\\", "/"))
	if filename == "." || !utf8.ValidString(filename) || utf8.RuneCountInString(filename) > 120 ||
		strings.ContainsFunc(filename, unicode.IsControl) {
		return "", errors.New("у файла должно быть имя длиной до 120 символов")
	}
	switch strings.ToLower(path.Ext(filename)) {
	case ".pdf", ".txt", ".md", ".docx":
	default:
		return "", errors.New("пришлите документ в формате PDF, TXT, MD или DOCX")
	}
	if size < 0 || size > MaxTelegramFileBytes {
		return "", errors.New("размер файла должен быть до 10 МБ")
	}
	return filename, nil
}

func (s *Service) UploadTelegram(ctx context.Context, owner TelegramOwner, messageID int64, name string, data []byte) (domain.Document, error) {
	name, err := TelegramFilename(name, int64(len(data)))
	if err != nil {
		return domain.Document{}, err
	}
	if len(data) == 0 || owner.TenantID == uuid.Nil || owner.BotID == uuid.Nil || owner.UserID <= 0 || messageID <= 0 {
		return domain.Document{}, errors.New("knowledge: invalid Telegram document")
	}
	var result domain.Document
	err = s.tx.Do(ctx, func(ctx context.Context) error {
		// Serialize changes to the bot-wide quota. No file downloads or model
		// calls run inside the transaction.
		if _, err := db.Executor(ctx, s.pool).Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 9163))", owner.BotID.String()); err != nil {
			return err
		}
		q := s.queries(ctx)
		existing, err := q.FindTelegramDocument(ctx, sqlcgen.FindTelegramDocumentParams{
			TenantID: owner.TenantID, BotID: owner.BotID, UserID: owner.UserID, MessageID: messageID,
		})
		if err == nil {
			result = document(existing.ID, existing.Title, existing.Filename, existing.Status, existing.Error, existing.CreatedAt, existing.UpdatedAt)
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		usage, err := q.TelegramDocumentUsage(ctx, sqlcgen.TelegramDocumentUsageParams{
			TenantID: owner.TenantID, BotID: owner.BotID, UserID: owner.UserID,
		})
		if err != nil {
			return err
		}
		if usage.Total >= telegramBotFiles || usage.UserFiles >= telegramUserFiles || usage.UserBytes+int64(len(data)) > telegramUserBytes {
			return ErrTelegramQuota
		}
		row, err := q.AddTelegramDocument(ctx, sqlcgen.AddTelegramDocumentParams{
			TenantID: owner.TenantID, BotID: owner.BotID, UserID: owner.UserID, MessageID: messageID,
			Title: name, Original: data, EmbedModel: s.modelName,
		})
		if err != nil {
			return err
		}
		result = document(row.ID, row.Title, row.Filename, row.Status, row.Error, row.CreatedAt, row.UpdatedAt)
		return s.queue.Enqueue(ctx, indexArgs{TenantID: owner.TenantID, DocumentID: row.ID}, &river.InsertOpts{MaxAttempts: 4})
	})
	return result, err
}

func (s *Service) ListTelegram(ctx context.Context, owner TelegramOwner) ([]domain.Document, error) {
	rows, err := s.queries(ctx).ListTelegramDocuments(ctx, sqlcgen.ListTelegramDocumentsParams{
		TenantID: owner.TenantID, BotID: owner.BotID, UserID: owner.UserID,
	})
	if err != nil {
		return nil, err
	}
	docs := make([]domain.Document, 0, len(rows))
	for _, row := range rows {
		doc := document(row.ID, row.Title, row.Filename, row.Status, row.Error, row.CreatedAt, row.UpdatedAt)
		doc.Chunks = row.Chunks
		docs = append(docs, doc)
	}
	return docs, nil
}

func (s *Service) DeleteTelegram(ctx context.Context, owner TelegramOwner, id uuid.UUID) error {
	count, err := s.queries(ctx).DeleteTelegramDocument(ctx, sqlcgen.DeleteTelegramDocumentParams{
		TenantID: owner.TenantID, BotID: owner.BotID, UserID: owner.UserID, ID: id,
	})
	if err == nil && count == 0 {
		return domain.ErrNotFound
	}
	return err
}

func (s *Service) SetPublication(ctx context.Context, tenant, id uuid.UUID, published bool) error {
	count, err := s.queries(ctx).SetDocumentPublication(ctx, sqlcgen.SetDocumentPublicationParams{TenantID: tenant, ID: id, Published: published})
	if err == nil && count == 0 {
		return domain.ErrNotFound
	}
	return err
}

type PublishedSnippet struct {
	ID      int64
	Title   string
	Excerpt string
}

func (s *Service) PublishedSnippets(ctx context.Context, tenant, bot uuid.UUID, query string) ([]PublishedSnippet, error) {
	if query == "" {
		return nil, nil
	}
	rows, err := s.queries(ctx).FindPublishedSnippets(ctx, sqlcgen.FindPublishedSnippetsParams{Audience: bot, TenantID: tenant, Question: query})
	if err != nil {
		return nil, err
	}
	results := make([]PublishedSnippet, 0, len(rows))
	for _, row := range rows {
		snippet := strings.NewReplacer("[[", "", "]]", "").Replace(row.Excerpt)
		results = append(results, PublishedSnippet{ID: row.ID, Title: row.Title, Excerpt: strings.Join(strings.Fields(snippet), " ")})
	}
	return results, nil
}
