package knowledge

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"

	"closerai/internal/llm"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pgvector/pgvector-go"
)

// ErrConflict сообщает, что прочитанная перед векторизацией версия уже устарела.
var ErrConflict = errors.New("документ уже изменён другим запросом; повторите индексацию")

// ErrNotFound одинаков для отсутствующего и чужого документа: чужие ID не раскрываются.
var ErrNotFound = errors.New("документ не найден в этой компании")

// Service связывает обработку документов, модель и PostgreSQL.
// Пул и клиент модели создаются снаружи и могут использоваться несколькими запросами.
type Service struct {
	pool      *pgxpool.Pool
	model     llm.Provider
	modelName string
}

// NewService получает имя именно той embedding-модели, которую использует model.
// Оно сохраняется с документом, чтобы поиск не смешивал векторы разных моделей.
func NewService(pool *pgxpool.Pool, model llm.Provider, modelName string) *Service {
	return &Service{pool: pool, model: model, modelName: modelName}
}

// IndexResult возвращается после сохранения или обнаружения неизменённого документа.
// Unchanged=true означает, что повторный вызов модели и запись в БД не потребовались.
type IndexResult struct {
	DocumentID uuid.UUID `json:"document_id"`
	Chunks     int       `json:"chunks"`
	Unchanged  bool      `json:"unchanged"`
}

// IndexFile создаёт документ при documentID=Nil, иначе заменяет документ своей компании.
// tenantID должен быть получен из доверенного источника, например проверенной сессии.
// Ошибка не оставляет частично заменённый документ: новые данные фиксируются вместе.
func (s *Service) IndexFile(ctx context.Context, tenantID, documentID uuid.UUID, filename, title string, data []byte) (IndexResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if tenantID == uuid.Nil || strings.TrimSpace(title) == "" || len(title) > 500 || s.modelName == "" {
		return IndexResult{}, fmt.Errorf("индексация: нужны компания, модель и заголовок до 500 байт")
	}
	// 1. Получаем текст и чанки.
	text, err := Extract(filename, data)
	if err != nil {
		return IndexResult{}, err
	}
	options := DefaultChunkOptions()
	chunks, err := Split(text, options)
	if err != nil {
		return IndexResult{}, err
	}
	// В хеш включены настройки: изменение алгоритма или модели требует новых векторов.
	settings := fmt.Sprintf("%s/%d/%d", PipelineVersion, options.MaxRunes, options.OverlapRunes)
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte(text+"\x00"+title+"\x00"+s.modelName+"\x00"+settings)))
	// 2. Для существующего документа проверяем владельца и необходимость обновления.
	var revision int64
	if documentID != uuid.Nil {
		// Проверяем владельца до вызова модели. Запоминаем revision для проверки
		// при сохранении: за время вычисления векторов документ мог измениться.
		var previousHash, status string
		err := s.pool.QueryRow(ctx, `SELECT revision, content_hash, status FROM documents WHERE tenant_id=$1 AND id=$2`, tenantID, documentID).Scan(&revision, &previousHash, &status)
		if errors.Is(err, pgx.ErrNoRows) {
			return IndexResult{}, ErrNotFound
		}
		if err != nil {
			return IndexResult{}, fmt.Errorf("индексация: документ: %w", err)
		}
		// Совпадение содержимого позволяет переиспользовать только готовую версию.
		if previousHash == hash && status == "ready" {
			return IndexResult{DocumentID: documentID, Chunks: len(chunks), Unchanged: true}, nil
		}
	}
	// 3. Вызываем модель до транзакции: база не ждёт сеть с удерживаемыми блокировками.
	vectors, err := s.embedChunks(ctx, chunks)
	if err != nil {
		return IndexResult{}, err
	}
	// 4. Сохраняем документ и все чанки одной транзакцией.
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return IndexResult{}, err
	}
	// При любой ошибке откатываем транзакцию. После успешного Commit откат безвреден.
	// Для очистки используем отдельный контекст: контекст запроса уже мог быть отменён.
	defer tx.Rollback(context.Background())
	if documentID == uuid.Nil {
		documentID = uuid.New()
		_, err = tx.Exec(ctx, `INSERT INTO documents (id, tenant_id, title, source_type, status, content_hash, embed_model, pipeline_version, revision, extracted_text)
            VALUES ($1,$2,$3,'file','ready',$4,$5,$6,1,$7)`, documentID, tenantID, title, hash, s.modelName, PipelineVersion, text)
	} else {
		// Условие revision защищает от потери параллельного изменения без долгой
		// блокировки на время работы модели. Только одна задача обновит прежнюю версию.
		var savedID uuid.UUID
		err = tx.QueryRow(ctx, `UPDATE documents SET title=$3, status='ready', error=NULL, content_hash=$4,
            embed_model=$5, pipeline_version=$6, revision=revision+1, extracted_text=$7, updated_at=now()
            WHERE tenant_id=$1 AND id=$2 AND revision=$8 RETURNING id`, tenantID, documentID, title, hash, s.modelName, PipelineVersion, text, revision).Scan(&savedID)
		if errors.Is(err, pgx.ErrNoRows) {
			return IndexResult{}, ErrConflict
		}
	}
	if err != nil {
		return IndexResult{}, fmt.Errorf("индексация: запись документа: %w", err)
	}
	// Удаление старых чанков и вставка новых фиксируются вместе. Ошибка сохраняет старую версию.
	if _, err := tx.Exec(ctx, `DELETE FROM chunks WHERE tenant_id=$1 AND document_id=$2`, tenantID, documentID); err != nil {
		return IndexResult{}, err
	}
	for index, chunk := range chunks {
		// pgvector-go формирует строковое представление вектора. Передаём его параметром,
		// а PostgreSQL преобразует text в vector; SQL не собирается из входного текста.
		_, err := tx.Exec(ctx, `INSERT INTO chunks (tenant_id, document_id, chunk_index, content, embedding, section, start_rune, end_rune)
            VALUES ($1,$2,$3,$4,$5::text::vector,$6,$7,$8)`, tenantID, documentID, chunk.Index, chunk.Content, pgvector.NewVector(vectors[index]).String(), chunk.Section, chunk.StartRune, chunk.EndRune)
		if err != nil {
			return IndexResult{}, fmt.Errorf("индексация: чанк %d: %w", index, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return IndexResult{}, fmt.Errorf("индексация: commit: %w", err)
	}
	return IndexResult{DocumentID: documentID, Chunks: len(chunks), Unchanged: false}, nil
}

// embedChunks получает векторы пакетами по 16 текстов.
// vectors[i] соответствует chunks[i]; при ошибке частичный результат не возвращается.
func (s *Service) embedChunks(ctx context.Context, chunks []Chunk) ([][]float32, error) {
	const batchSize = 16
	vectors := make([][]float32, 0, len(chunks))
	for start := 0; start < len(chunks); start += batchSize {
		end := min(start+batchSize, len(chunks))
		texts := make([]string, 0, end-start)
		for _, chunk := range chunks[start:end] {
			texts = append(texts, chunk.Content)
		}
		batch, err := s.model.Embed(ctx, texts)
		if err != nil {
			return nil, fmt.Errorf("индексация: BGE-M3: %w", err)
		}
		if len(batch) != len(texts) {
			return nil, fmt.Errorf("индексация: неверное число векторов")
		}
		// Проверка нужна и здесь: Provider может быть не только клиентом Ollama.
		for _, vector := range batch {
			if err := llm.ValidateEmbedding(vector); err != nil {
				return nil, err
			}
		}
		vectors = append(vectors, batch...)
	}
	return vectors, nil
}

// Delete удаляет документ только в указанной компании. Связанные чанки удаляет
// PostgreSQL по внешнему ключу с ON DELETE CASCADE, отдельный DELETE для них не нужен.
func (s *Service) Delete(ctx context.Context, tenantID, documentID uuid.UUID) error {
	result, err := s.pool.Exec(ctx, `DELETE FROM documents WHERE tenant_id=$1 AND id=$2`, tenantID, documentID)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
