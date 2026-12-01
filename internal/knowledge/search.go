package knowledge

import (
	"context"
	"fmt"
	"math"
	"strings"

	"closerai/internal/llm"
	"github.com/google/uuid"
	"github.com/pgvector/pgvector-go"
)

// Source содержит найденный текст и сведения для показа источника ответа.
// Content — копия текста: после переиндексации прежний ChunkID может исчезнуть.
// Similarity измеряет близость векторов, Score — итог объединения мест в списках.
type Source struct {
	ChunkID    int64     `json:"chunk_id"`
	DocumentID uuid.UUID `json:"document_id"`
	Title      string    `json:"title"`
	Section    string    `json:"section"`
	Content    string    `json:"content"`
	ChunkIndex int       `json:"chunk_index"`
	Similarity float64   `json:"similarity"`
	Score      float64   `json:"rrf_score"`
}

// Search объединяет списки по RRF: сумма 1/(60+место), где первое место равно 1.
// Similarity = 1 - косинусное расстояние; это не вероятность правильного ответа.
// Вектор вопроса должен быть получен той же моделью, что указана в s.modelName.
func (s *Service) Search(ctx context.Context, tenantID uuid.UUID, question string, vector []float32, limit int, minSimilarity float64) ([]Source, error) {
	if tenantID == uuid.Nil || strings.TrimSpace(question) == "" || limit < 1 || limit > 10 || math.IsNaN(minSimilarity) || minSimilarity < -1 || minSimilarity > 1 {
		return nil, fmt.Errorf("поиск: неверные параметры")
	}
	if err := llm.ValidateEmbedding(vector); err != nil {
		return nil, err
	}
	// Сначала ограничиваем компанию и модель. Точный поиск не теряет соседей
	// из-за фильтрации после HNSW; для большой базы понадобится отдельная оптимизация.
	// Части SQL читаются по порядку:
	// eligible — разрешённые чанки и их similarity;
	// vector_top и keyword_top — до 40 кандидатов по смыслу и по словам;
	// combined — вклады каждого места; UNION ALL сохраняет оба вклада одного чанка;
	// ranked — сумма вкладов, после которой выбираются лучшие источники.
	// Порог similarity действует на оба списка. При равных оценках ID задаёт устойчивый порядок.
	rows, err := s.pool.Query(ctx, `
        WITH eligible AS MATERIALIZED (
            SELECT c.id, c.document_id, d.title, c.section, c.content, c.chunk_index, c.tsv,
                1 - (c.embedding <=> $3::text::vector) AS similarity
            FROM chunks c JOIN documents d ON d.id=c.document_id AND d.tenant_id=c.tenant_id
            WHERE c.tenant_id=$1 AND d.status='ready' AND d.embed_model=$4
        ), vector_top AS (
            SELECT id, row_number() OVER (ORDER BY similarity DESC, id) AS position
            FROM eligible WHERE similarity >= $5 ORDER BY similarity DESC, id LIMIT 40
        ), keyword_top AS (
            SELECT id, row_number() OVER (ORDER BY ts_rank_cd(tsv, plainto_tsquery('russian',$2)) DESC, id) AS position
            FROM eligible WHERE tsv @@ plainto_tsquery('russian',$2) AND similarity >= $5
            ORDER BY ts_rank_cd(tsv, plainto_tsquery('russian',$2)) DESC, id LIMIT 40
        ), combined AS (
            SELECT id, 1.0/(60+position) AS score FROM vector_top
            UNION ALL SELECT id, 1.0/(60+position) AS score FROM keyword_top
        ), ranked AS (
            SELECT id, sum(score)::double precision AS score FROM combined GROUP BY id
        )
        SELECT e.id, e.document_id, e.title, e.section, e.content, e.chunk_index, e.similarity, r.score
        FROM ranked r JOIN eligible e ON e.id=r.id ORDER BY r.score DESC, e.similarity DESC, e.id LIMIT $6`,
		tenantID, question, pgvector.NewVector(vector).String(), s.modelName, minSimilarity, limit)
	if err != nil {
		return nil, fmt.Errorf("поиск: PostgreSQL: %w", err)
	}
	defer rows.Close()
	sources := make([]Source, 0)
	for rows.Next() {
		var source Source
		if err := rows.Scan(&source.ChunkID, &source.DocumentID, &source.Title, &source.Section, &source.Content, &source.ChunkIndex, &source.Similarity, &source.Score); err != nil {
			return nil, err
		}
		sources = append(sources, source)
	}
	// Next может завершиться из-за ошибки чтения соединения, а не конца результата.
	return sources, rows.Err()
}
