package llm

import "context"

// Role задаёт назначение сообщения: инструкции, вопрос пользователя или ответ модели.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

// Message — одно сообщение промпта. JSON-теги соответствуют полям API Ollama.
type Message struct {
	Role    Role   `json:"role"`
	Content string `json:"content"`
}

// ChatOptions управляет генерацией: меньшая Temperature уменьшает вариативность,
// но сама по себе не гарантирует фактическую правильность ответа.
type ChatOptions struct {
	Temperature float32
	// JSONSchema, если задана, заставляет модель вернуть JSON по схеме (нужно для вердиктов).
	JSONSchema any
}

// Provider — единственная точка доступа к модели. Остальной код не знает,
// что внутри Ollama, поэтому модель или провайдера можно заменить здесь.
type Provider interface {
	// Chat возвращает текст ответа на переданную последовательность сообщений.
	Chat(ctx context.Context, msgs []Message, opts ChatOptions) (string, error)
	// Embed возвращает по одному вектору на текст в том же порядке, что и texts.
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}
