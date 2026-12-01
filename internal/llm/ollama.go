package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// EmbeddingDimensions соответствует BGE-M3 и столбцу vector(1024) в PostgreSQL.
// Одного изменения этой константы недостаточно для перехода на другую модель.
const EmbeddingDimensions = 1024

// Ollama использует обычный HTTP: токенизацию и вычисления выполняет сама модель.
type Ollama struct {
	baseURL    string
	chatModel  string
	embedModel string
	client     *http.Client
}

// NewOllama проверяет настройки и создаёт переиспользуемый HTTP-клиент.
// Сеть здесь не вызывается: наличие моделей проверится при первом Embed или Chat.
func NewOllama(baseURL, chatModel, embedModel string) (*Ollama, error) {
	address, err := url.Parse(baseURL)
	if err != nil || address.Host == "" || (address.Scheme != "http" && address.Scheme != "https") || address.RawQuery != "" || address.Fragment != "" || address.User != nil {
		return nil, fmt.Errorf("ollama: некорректный URL")
	}
	if strings.TrimSpace(chatModel) == "" || strings.TrimSpace(embedModel) == "" {
		return nil, fmt.Errorf("ollama: имена моделей обязательны")
	}
	return &Ollama{
		baseURL:    strings.TrimRight(baseURL, "/"),
		chatModel:  chatModel,
		embedModel: embedModel,
		client:     &http.Client{Timeout: 2 * time.Minute},
	}, nil
}

// EmbedModel позволяет передать knowledge то же имя модели, что используется в запросах.
func (o *Ollama) EmbedModel() string { return o.embedModel }

// Embed превращает тексты в векторы: проверка входа → JSON-запрос → HTTP →
// проверка количества и содержимого векторов. Токенизацию выполняет Ollama.
func (o *Ollama) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 || len(texts) > 32 {
		return nil, fmt.Errorf("ollama: ожидается от 1 до 32 текстов")
	}
	for _, text := range texts {
		if strings.TrimSpace(text) == "" {
			return nil, fmt.Errorf("ollama: пустой текст")
		}
	}
	// Input остаётся массивом даже для одного текста, поэтому формат ответа всегда один.
	request := struct {
		Model    string   `json:"model"`
		Input    []string `json:"input"`
		Truncate bool     `json:"truncate"`
	}{
		Model:    o.embedModel,
		Input:    texts,
		Truncate: false,
	}
	var response struct {
		Embeddings [][]float32 `json:"embeddings"`
	}
	// truncate=false: превышение контекста должно быть ошибкой, а не потерей конца текста.
	if err := o.post(ctx, "/api/embed", request, &response); err != nil {
		return nil, err
	}
	// Если модель пропустила текст, привязка «чанк → вектор» стала бы неверной.
	if len(response.Embeddings) != len(texts) {
		return nil, fmt.Errorf("ollama: число векторов не совпадает с числом текстов")
	}
	for _, vector := range response.Embeddings {
		if err := ValidateEmbedding(vector); err != nil {
			return nil, err
		}
	}
	return response.Embeddings, nil
}

// ValidateEmbedding отбрасывает данные, непригодные для хранения и косинусного поиска.
// У нулевого вектора нет направления, а NaN и бесконечности портят вычисление расстояния.
func ValidateEmbedding(vector []float32) error {
	if len(vector) != EmbeddingDimensions {
		return fmt.Errorf("embedding: размерность %d, ожидается %d", len(vector), EmbeddingDimensions)
	}
	// Суммы квадратов достаточно для проверки нулевой длины; квадратный корень не нужен.
	// float64 при накоплении позволяет избежать переполнения при возведении float32 в квадрат.
	var norm float64
	for _, value := range vector {
		if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
			return fmt.Errorf("embedding: нечисловое или бесконечное значение")
		}
		norm += float64(value) * float64(value)
	}
	if norm == 0 {
		return fmt.Errorf("embedding: нулевой вектор")
	}
	return nil
}

// Chat получает один завершённый ответ. stream=false отключает поток отдельных JSON-фрагментов.
// num_ctx ограничивает окно контекста модели, num_predict — число генерируемых токенов.
func (o *Ollama) Chat(ctx context.Context, messages []Message, options ChatOptions) (string, error) {
	request := struct {
		Model    string         `json:"model"`
		Messages []Message      `json:"messages"`
		Stream   bool           `json:"stream"`
		Format   any            `json:"format,omitempty"`
		Options  map[string]any `json:"options"`
	}{
		Model:    o.chatModel,
		Messages: messages,
		Stream:   false,
		Format:   options.JSONSchema,
		Options: map[string]any{
			"temperature": options.Temperature,
			"num_predict": 768,
			"num_ctx":     8192,
		},
	}
	var response struct {
		Message    Message `json:"message"`
		Done       bool    `json:"done"`
		DoneReason string  `json:"done_reason"`
	}
	if err := o.post(ctx, "/api/chat", request, &response); err != nil {
		return "", err
	}
	// HTTP 200 ещё не гарантирует пригодный ответ: генерация могла оборваться по лимиту.
	if !response.Done || response.DoneReason == "length" || strings.TrimSpace(response.Message.Content) == "" {
		return "", fmt.Errorf("ollama: пустой или незавершённый ответ")
	}
	return strings.TrimSpace(response.Message.Content), nil
}

// post выполняет общие шаги Embed и Chat. output — указатель на структуру,
// в которую encoding/json запишет ответ; сетевые ошибки возвращаются вызывающему коду.
func (o *Ollama) post(ctx context.Context, path string, input, output any) error {
	body, err := json.Marshal(input)
	if err != nil {
		return fmt.Errorf("ollama: запрос JSON: %w", err)
	}
	// Отмена контекста прерывает HTTP-запрос; таймаут клиента задаёт дополнительный предел.
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, o.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("ollama: запрос: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := o.client.Do(request)
	if err != nil {
		return fmt.Errorf("ollama: HTTP: %w", err)
	}
	defer response.Body.Close()
	// Ограничиваем память даже при некорректном ответе сервиса. Лишний байт выявляет превышение.
	const limit = 8 << 20
	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return fmt.Errorf("ollama: чтение ответа: %w", err)
	}
	if len(data) > limit {
		return fmt.Errorf("ollama: слишком большой ответ")
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("ollama: %s: HTTP %d (проверьте сервис и установленную модель)", path, response.StatusCode)
	}
	// Сначала проверяем поле ошибки, затем читаем ожидаемую структуру результата.
	// Сырое сообщение сервиса не включаем в ошибку: оно может содержать текст документа.
	var failure struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(data, &failure); err != nil {
		return fmt.Errorf("ollama: JSON: %w", err)
	}
	if failure.Error != "" {
		return fmt.Errorf("ollama: модель вернула ошибку; проверьте журнал Ollama")
	}
	if err := json.Unmarshal(data, output); err != nil {
		return fmt.Errorf("ollama: результат JSON: %w", err)
	}
	return nil
}
