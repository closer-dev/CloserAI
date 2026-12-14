package knowledge

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pgvector/pgvector-go"
	"github.com/riverqueue/river"

	"closerai/internal/kernel"
	"closerai/internal/knowledge/api"
	"closerai/internal/knowledge/domain"
	"closerai/internal/knowledge/infra/parser"
	"closerai/internal/knowledge/infra/postgres/sqlcgen"
	"closerai/internal/platform/db"
	"closerai/internal/platform/jobs"
	"closerai/internal/platform/llm"
)

type Service struct {
	pool      *pgxpool.Pool
	tx        *db.TxManager
	queue     *jobs.Queue
	model     llm.Provider
	modelName string
	chunks    domain.ChunkOptions
}

func New(pool *pgxpool.Pool, queue *jobs.Queue, model llm.Provider, modelName string, chunks domain.ChunkOptions) *Service {
	s := &Service{pool: pool, tx: db.NewTxManager(pool), queue: queue, model: model, modelName: modelName, chunks: chunks}
	jobs.Register(queue, &indexWorker{service: s})
	return s
}

func (s *Service) Routes(r gin.IRouter) { api.Routes(r, s) }

func (s *Service) queries(ctx context.Context) *sqlcgen.Queries {
	return sqlcgen.New(db.Executor(ctx, s.pool))
}

func (s *Service) Upload(ctx context.Context, tenant uuid.UUID, title, filename string, data []byte) (domain.Document, error) {
	var doc domain.Document
	err := s.tx.Do(ctx, func(ctx context.Context) error {
		row, err := s.queries(ctx).AddDocument(ctx, sqlcgen.AddDocumentParams{
			TenantID: tenant, Title: title, Filename: filename, Original: data, EmbedModel: s.modelName,
		})
		if err != nil {
			return err
		}
		doc = document(row.ID, row.Title, row.Filename, row.Status, row.Error, row.CreatedAt, row.UpdatedAt)
		return s.queue.Enqueue(ctx, indexArgs{TenantID: tenant, DocumentID: row.ID}, &river.InsertOpts{MaxAttempts: 4})
	})
	return doc, err
}

func document(id uuid.UUID, title, filename, status string, problem pgtype.Text, createdAt, updatedAt time.Time) domain.Document {
	return domain.Document{ID: id, Title: title, Filename: filename, Status: status, Error: problem.String, CreatedAt: createdAt, UpdatedAt: updatedAt}
}

func (s *Service) List(ctx context.Context, tenant uuid.UUID) ([]domain.Document, error) {
	rows, err := s.queries(ctx).ListDocuments(ctx, tenant)
	if err != nil {
		return nil, err
	}
	docs := make([]domain.Document, 0, len(rows))
	for _, row := range rows {
		doc := document(row.ID, row.Title, row.Filename, row.Status, row.Error, row.CreatedAt, row.UpdatedAt)
		doc.Published = row.Published
		doc.Chunks = row.Chunks
		doc.IndexRetryable = row.IndexRetryable
		docs = append(docs, doc)
	}
	return docs, nil
}

func (s *Service) Retry(ctx context.Context, tenant, id uuid.UUID) error {
	return s.tx.Do(ctx, func(ctx context.Context) error {
		count, err := s.queries(ctx).RetryDocument(ctx, sqlcgen.RetryDocumentParams{
			TenantID: tenant, ID: id, EmbedModel: s.modelName,
		})
		if err != nil {
			return err
		}
		if count == 0 {
			return domain.ErrIndexRetry
		}
		return s.queue.Enqueue(ctx, indexArgs{TenantID: tenant, DocumentID: id}, &river.InsertOpts{MaxAttempts: 4})
	})
}

func (s *Service) Delete(ctx context.Context, tenant, id uuid.UUID) error {
	count, err := s.queries(ctx).DeleteDocument(ctx, sqlcgen.DeleteDocumentParams{TenantID: tenant, ID: id})
	if err == nil && count == 0 {
		return domain.ErrNotFound
	}
	return err
}

func (s *Service) Search(ctx context.Context, tenant uuid.UUID, scope kernel.KnowledgeScope, question string, vector []float32) ([]kernel.Source, error) {
	if err := llm.ValidateEmbedding(vector); err != nil {
		return nil, err
	}
	if scope.PreviewDocument != uuid.Nil && (scope.Audience == uuid.Nil || scope.PublishedOnly || scope.BotID != uuid.Nil || scope.TelegramUser != 0) {
		return nil, errors.New("knowledge: invalid preview")
	}
	if (scope.TelegramUser != 0 || scope.BotID != uuid.Nil) && (scope.Audience != uuid.Nil || scope.PublishedOnly) {
		return nil, errors.New("knowledge: ambiguous scope")
	}
	access := "team"
	switch {
	case scope.PublishedOnly:
		access = "published"
	case scope.BotID != uuid.Nil || scope.TelegramUser != 0:
		// Invalid personal scopes must never fall back to the team's documents.
		if scope.BotID == uuid.Nil || scope.TelegramUser <= 0 {
			return nil, errors.New("knowledge: incomplete personal scope")
		}
		access = "personal"
	}
	rows, err := s.queries(ctx).SearchChunks(ctx, sqlcgen.SearchChunksParams{
		TenantID: tenant, Question: question, QueryEmbedding: pgvector.NewVector(vector), EmbedModel: s.modelName,
		Audience: uuid.NullUUID{UUID: scope.Audience, Valid: scope.Audience != uuid.Nil}, PreviewDocument: uuid.NullUUID{UUID: scope.PreviewDocument, Valid: scope.PreviewDocument != uuid.Nil}, Access: access, BotID: uuid.NullUUID{UUID: scope.BotID, Valid: scope.BotID != uuid.Nil}, UserID: scope.TelegramUser,
	})
	if err != nil {
		return nil, err
	}
	sources := make([]kernel.Source, 0, len(rows))
	for _, row := range rows {
		sources = append(sources, kernel.Source{
			ChunkID: row.ID, DocumentID: row.DocumentID, Title: row.Title, Section: row.Section,
			Content: row.Content, ChunkIndex: row.ChunkIndex, Similarity: row.Similarity, Score: row.RrfScore,
		})
	}
	return sources, nil
}

type indexArgs struct {
	TenantID   uuid.UUID `json:"tenant_id"`
	DocumentID uuid.UUID `json:"document_id"`
}

func (indexArgs) Kind() string { return "index_document" }

type indexWorker struct {
	river.WorkerDefaults[indexArgs]
	service *Service
}

func (*indexWorker) Timeout(*river.Job[indexArgs]) time.Duration { return 15 * time.Minute }

func (w *indexWorker) Work(ctx context.Context, job *river.Job[indexArgs]) error {
	s := w.service
	a := job.Args
	row, err := s.queries(ctx).StartIndexing(ctx, sqlcgen.StartIndexingParams{TenantID: a.TenantID, ID: a.DocumentID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	text, err := parser.Extract(row.Filename, row.Original)
	if err != nil {
		return w.cancel(ctx, a, err, false)
	}
	chunks, err := domain.Split(text, s.chunks)
	if err != nil {
		return w.cancel(ctx, a, err, false)
	}
	if row.EmbedModel != s.modelName {
		return w.cancel(ctx, a, errors.New("модель поиска изменилась. Запустите индексацию повторно"), true)
	}
	vectors, err := s.embed(ctx, chunks)
	if err == nil {
		err = s.tx.Do(ctx, func(ctx context.Context) error {
			q := s.queries(ctx)
			updated, err := q.FinishIndexing(ctx, sqlcgen.FinishIndexingParams{TenantID: a.TenantID, ID: a.DocumentID})
			if err != nil || updated == 0 {
				return err
			}
			for i, chunk := range chunks {
				if err := q.AddChunk(ctx, sqlcgen.AddChunkParams{
					TenantID: a.TenantID, DocumentID: a.DocumentID, ChunkIndex: int32(chunk.Index),
					Content: chunk.Content, Section: chunk.Section, Embedding: pgvector.NewVector(vectors[i]),
				}); err != nil {
					return err
				}
			}
			return nil
		})
	}
	if err == nil {
		return nil
	}
	// The work context may have expired. Record the status using a bounded context.
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	details := "Не удалось завершить индексацию"
	if errors.Is(err, llm.ErrUnavailable) {
		details = "Модель поиска временно недоступна"
	}
	if job.Attempt >= job.MaxAttempts {
		return errors.Join(err, w.fail(recordCtx, a, errors.New(details), true))
	}
	return errors.Join(err, s.queries(recordCtx).WaitForIndexRetry(recordCtx, sqlcgen.WaitForIndexRetryParams{
		TenantID: a.TenantID, ID: a.DocumentID, Error: pgtype.Text{String: details + ". Повторим автоматически.", Valid: true},
	}))
}

func (w *indexWorker) cancel(ctx context.Context, a indexArgs, err error, retryable bool) error {
	if saveErr := w.fail(ctx, a, err, retryable); saveErr != nil {
		return saveErr
	}
	return river.JobCancel(err)
}

func (w *indexWorker) fail(ctx context.Context, a indexArgs, err error, retryable bool) error {
	return w.service.queries(ctx).FailIndexing(ctx, sqlcgen.FailIndexingParams{
		TenantID: a.TenantID, ID: a.DocumentID, Error: pgtype.Text{String: err.Error(), Valid: true}, IndexRetryable: retryable,
	})
}

func (s *Service) embed(ctx context.Context, chunks []domain.Chunk) ([][]float32, error) {
	vectors := make([][]float32, 0, len(chunks))
	const batchSize = 16
	for start := 0; start < len(chunks); start += batchSize {
		texts := make([]string, 0, batchSize)
		for _, chunk := range chunks[start:min(start+batchSize, len(chunks))] {
			texts = append(texts, chunk.Content)
		}
		batch, err := s.model.Embed(ctx, texts)
		if err != nil {
			return nil, err
		}
		if len(batch) != len(texts) {
			return nil, fmt.Errorf("knowledge: invalid embedding batch size %d", len(batch))
		}
		for _, vector := range batch {
			if err := llm.ValidateEmbedding(vector); err != nil {
				return nil, err
			}
		}
		vectors = append(vectors, batch...)
	}
	return vectors, nil
}

func (s *Service) Profile() string { return s.modelName }
