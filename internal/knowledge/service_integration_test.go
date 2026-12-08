package knowledge

import (
	"context"
	"io"
	"log/slog"
	"os"
	"testing"

	"closerai/internal/knowledge/domain"
	"closerai/internal/platform/db"
	"closerai/internal/platform/jobs"
	"closerai/internal/platform/llm"

	"github.com/google/uuid"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/require"
)

func TestIndexRetryKeepsOriginalAndUsesCurrentModel(t *testing.T) {
	database := os.Getenv("TEST_DATABASE_URL")
	if database == "" {
		t.Skip("TEST_DATABASE_URL is required")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, database)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.NoError(t, db.Migrate(ctx, pool))
	require.NoError(t, jobs.Migrate(ctx, pool))
	tenant := uuid.New()
	_, err = pool.Exec(ctx, "INSERT INTO tenants (id, name) VALUES ($1, 'Index QA')", tenant)
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = pool.Exec(ctx, "DELETE FROM tenants WHERE id = $1", tenant) })
	queue := jobs.New(pool, slog.New(slog.NewTextHandler(io.Discard, nil)), jobs.Config{})
	require.NoError(t, queue.Start(ctx)) // Enqueue real jobs, then invoke each attempt deterministically below.
	up := false
	model := llm.Fake{EmbedFunc: func(_ context.Context, texts []string) ([][]float32, error) {
		if !up {
			return nil, llm.ErrUnavailable
		}
		require.Equal(t, []string{"Сборка занимает семь рабочих дней."}, texts)
		vector := make([]float32, 1024)
		vector[0] = 1
		return [][]float32{vector}, nil
	}}
	service := &Service{
		pool: pool, tx: db.NewTxManager(pool), queue: queue, model: model, modelName: "bge-m3",
		chunks: domain.ChunkOptions{MaxRunes: 1500, OverlapRunes: 150},
	}
	doc, err := service.Upload(ctx, tenant, "Сборка", "build.md", []byte("Сборка занимает семь рабочих дней."))
	require.NoError(t, err)
	args := indexArgs{TenantID: tenant, DocumentID: doc.ID}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, "DELETE FROM river_job WHERE kind = 'index_document' AND args->>'document_id' = $1", doc.ID.String())
	})
	worker := &indexWorker{service: service}
	work := func(attempt int) error {
		return worker.Work(ctx, &river.Job[indexArgs]{Args: args, JobRow: &rivertype.JobRow{Attempt: attempt, MaxAttempts: 4}})
	}
	read := func() domain.Document {
		docs, err := service.List(ctx, tenant)
		require.NoError(t, err)
		require.Len(t, docs, 1)
		return docs[0]
	}

	require.ErrorIs(t, work(1), llm.ErrUnavailable)
	require.Equal(t, "pending", read().Status)
	require.Contains(t, read().Error, "Повторим автоматически")
	require.ErrorIs(t, work(4), llm.ErrUnavailable)
	require.Equal(t, "failed", read().Status)
	require.True(t, read().IndexRetryable)
	require.Zero(t, read().Chunks)
	require.ErrorIs(t, service.Retry(ctx, uuid.New(), doc.ID), domain.ErrIndexRetry)

	service.modelName = "bge-m3:latest"
	require.NoError(t, service.Retry(ctx, tenant, doc.ID))
	require.ErrorIs(t, service.Retry(ctx, tenant, doc.ID), domain.ErrIndexRetry)
	up = true
	require.NoError(t, work(1))
	actual := read()
	require.Equal(t, "ready", actual.Status)
	require.False(t, actual.IndexRetryable)
	require.Empty(t, actual.Error)
	require.EqualValues(t, 1, actual.Chunks)
}
