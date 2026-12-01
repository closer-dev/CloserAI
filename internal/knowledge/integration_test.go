package knowledge

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"closerai/internal/llm"
	"closerai/internal/platform/db"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pressly/goose/v3"
)

// indexModel заменяет только модель: SQL и транзакции выполняются в настоящем PostgreSQL.
// Одинаковые ненулевые векторы позволяют отдельно проверить вклад словесного поиска в RRF.
// Каналы started/release удерживают две индексации до одновременной попытки сохранить версию.
type indexModel struct {
	fail    bool
	started chan struct{}
	release chan struct{}
}

func (m *indexModel) Chat(context.Context, []llm.Message, llm.ChatOptions) (string, error) {
	return "", nil
}
func (m *indexModel) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if m.fail {
		return nil, errors.New("тестовый сбой модели")
	}
	if m.started != nil {
		m.started <- struct{}{}
		select {
		case <-m.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	vectors := make([][]float32, len(texts))
	for index := range vectors {
		vectors[index] = make([]float32, 1024)
		vectors[index][0] = 1
	}
	return vectors, nil
}

// testPool применяет миграции в случайной схеме и регистрирует её удаление после теста.
// TEST_DATABASE_URL должен указывать на тестовую БД: расширение vector может быть создано в public.
func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL не задан: нужен PostgreSQL с pgvector")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	if _, err := admin.Exec(ctx, `CREATE EXTENSION IF NOT EXISTS vector WITH SCHEMA public`); err != nil {
		t.Fatal(err)
	}
	schema := "rag_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	// Имя создаётся только из UUID, пользовательский ввод не попадает в SQL-идентификатор.
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema + ",public"
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	// Явное имя не позволяет Goose принять таблицу версий из public за тестовую.
	// Goose использует глобальные настройки, поэтому этот тест нельзя делать parallel.
	previousTable := goose.TableName()
	goose.SetTableName(schema + ".goose_db_version")
	defer goose.SetTableName(previousTable)
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal("повтор миграций:", err)
	}
	var actualSchema string
	if err := pool.QueryRow(ctx, `SELECT table_schema FROM information_schema.tables WHERE table_name='documents' AND table_schema=$1`, schema).Scan(&actualSchema); err != nil {
		t.Fatal("миграции не создали отдельную схему:", err)
	}
	return pool
}

func TestPostgresIndexSearchIsolation(t *testing.T) {
	pool := testPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	tenantA, tenantB := uuid.New(), uuid.New()
	for _, tenant := range []uuid.UUID{tenantA, tenantB} {
		if _, err := pool.Exec(ctx, `INSERT INTO tenants(id,name) VALUES($1,'Тест')`, tenant); err != nil {
			t.Fatal(err)
		}
	}
	model := &indexModel{}
	service := NewService(pool, model, "test-bge")
	first, err := service.IndexFile(ctx, tenantA, uuid.Nil, "a.txt", "Возврат", []byte("Возврат товара в течение семи дней."))
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := service.IndexFile(ctx, tenantB, uuid.Nil, "b.txt", "Чужой документ", []byte("Возврат только для другой компании."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.IndexFile(ctx, tenantA, uuid.Nil, "c.txt", "Доставка", []byte("Доставка завтра.")); err != nil {
		t.Fatal(err)
	}
	unchanged, err := service.IndexFile(ctx, tenantA, first.DocumentID, "a.txt", "Возврат", []byte("Возврат товара в течение семи дней."))
	if err != nil || !unchanged.Unchanged {
		t.Fatal(unchanged, err)
	}
	vectors, _ := model.Embed(ctx, []string{"возврат"})
	sources, err := service.Search(ctx, tenantA, "возврат", vectors[0], 5, 0.45)
	if err != nil {
		t.Fatal(err)
	}
	if len(sources) != 2 || sources[0].DocumentID != first.DocumentID || sources[0].Score <= sources[1].Score {
		t.Fatalf("неверный RRF: %+v", sources)
	}
	for _, source := range sources {
		if source.DocumentID == foreign.DocumentID {
			t.Fatal("утечка tenant")
		}
	}
	wrongModel := NewService(pool, model, "other-model")
	if found, err := wrongModel.Search(ctx, tenantA, "возврат", vectors[0], 5, 0); err != nil || len(found) != 0 {
		t.Fatal("смешаны модели", err)
	}
	if _, err := service.IndexFile(ctx, tenantA, foreign.DocumentID, "a.txt", "Чужой", []byte("текст")); !errors.Is(err, ErrNotFound) {
		t.Fatal("чужой документ доступен", err)
	}
	if err := service.Delete(ctx, tenantA, foreign.DocumentID); !errors.Is(err, ErrNotFound) {
		t.Fatal("удалён чужой документ", err)
	}
	// Даже прямой SQL не может создать ссылку чанка на документ другой компании.
	if _, err := pool.Exec(ctx, `UPDATE chunks SET tenant_id=$1 WHERE document_id=$2`, tenantA, foreign.DocumentID); err == nil {
		t.Fatal("нет составного внешнего ключа")
	}
	model.fail = true
	if _, err := service.IndexFile(ctx, tenantA, first.DocumentID, "a.txt", "Новые правила", []byte("Новое содержимое")); err == nil {
		t.Fatal("сбой модели проигнорирован")
	}
	model.fail = false
	var title string
	if err := pool.QueryRow(ctx, `SELECT title FROM documents WHERE id=$1`, first.DocumentID).Scan(&title); err != nil || title != "Возврат" {
		t.Fatal("старая версия потеряна", err)
	}
	// Ошибка вставки после DELETE обязана откатить и удаление старых чанков, и UPDATE документа.
	if _, err := pool.Exec(ctx, `ALTER TABLE chunks ADD CONSTRAINT reject_test_content CHECK (content <> 'Запрет')`); err != nil {
		t.Fatal(err)
	}
	if _, err := service.IndexFile(ctx, tenantA, first.DocumentID, "a.txt", "Новые правила", []byte("Запрет")); err == nil {
		t.Fatal("ожидалась ошибка ограничения")
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM chunks WHERE document_id=$1 AND content LIKE 'Возврат%'`, first.DocumentID).Scan(&count); err != nil || count != 1 {
		t.Fatal("откат потерял чанк", err)
	}
	// Две задачи читают одну revision; только одна может зафиксировать новую версию.
	concurrent := &indexModel{started: make(chan struct{}, 2), release: make(chan struct{})}
	concurrentService := NewService(pool, concurrent, "test-bge")
	results := make(chan error, 2)
	for _, content := range []string{"Версия один", "Версия два"} {
		go func() {
			_, err := concurrentService.IndexFile(ctx, tenantA, first.DocumentID, "a.txt", "Возврат", []byte(content))
			results <- err
		}()
	}
	for range 2 {
		select {
		case <-concurrent.started:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	close(concurrent.release)
	firstError, secondError := <-results, <-results
	if !((firstError == nil && errors.Is(secondError, ErrConflict)) || (secondError == nil && errors.Is(firstError, ErrConflict))) {
		t.Fatal("нет контроля версии", firstError, secondError)
	}
	if err := service.Delete(ctx, tenantA, first.DocumentID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM chunks WHERE document_id=$1`, first.DocumentID).Scan(&count); err != nil || count != 0 {
		t.Fatal("каскадное удаление не работает", err)
	}
}
