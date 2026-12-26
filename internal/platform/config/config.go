// Package config загружает настройки приложения из переменных окружения.
package config

import (
	"fmt"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"
)

type Config struct {
	TrustedProxies             []string `env:"TRUSTED_PROXIES" envSeparator:","`
	GenerationDailyBudget      int64    `env:"GENERATION_DAILY_BUDGET" envDefault:"1000000"`
	GenerationGlobalConcurrent int      `env:"GENERATION_GLOBAL_CONCURRENT" envDefault:"4"`
	GenerationTenantConcurrent int      `env:"GENERATION_TENANT_CONCURRENT" envDefault:"2"`
	Env                        string   `env:"APP_ENV" envDefault:"dev"`
	HTTPAddr                   string   `env:"HTTP_ADDR" envDefault:":8080"`
	PublicURL                  string   `env:"PUBLIC_URL" envDefault:"http://localhost:8080"`

	AgentToolsFile string `env:"AGENT_TOOLS_FILE"`
	DatabaseURL    string `env:"DATABASE_URL,required"`

	JWTSecret     string `env:"JWT_SECRET,required"`
	EncryptionKey string `env:"ENCRYPTION_KEY,required"` // base64, 32 байта (AES-256)

	// Почта. Если SMTP_HOST пуст, письма не отправляются, а пишутся в лог (для разработки).
	SMTPHost     string `env:"SMTP_HOST"`
	SMTPPort     int    `env:"SMTP_PORT" envDefault:"587"`
	SMTPUser     string `env:"SMTP_USER"`
	SMTPPassword string `env:"SMTP_PASSWORD"`
	SMTPFrom     string `env:"SMTP_FROM" envDefault:"CloserAI <noreply@localhost>"`

	TelegramMode string `env:"TG_MODE" envDefault:"polling"` // webhook (нужен HTTPS) | polling
	// TG_API_URL — свой сервер Bot API; пусто — https://api.telegram.org.
	TelegramDemoFAQ       bool          `env:"TG_DEMO_FAQ"`
	TelegramAPIURL        string        `env:"TG_API_URL"`
	TelegramBotToken      string        `env:"TG_BOT_TOKEN"`
	TelegramBotOwnerEmail string        `env:"TG_BOT_OWNER_EMAIL"`
	ConversationAutoClose time.Duration `env:"CONVERSATION_AUTO_CLOSE" envDefault:"24h"`

	SpeechURL   string `env:"SPEECH_API_URL"`
	SpeechKey   string `env:"SPEECH_API_KEY"`
	SpeechModel string `env:"SPEECH_MODEL" envDefault:"whisper-1"`

	OllamaURL            string `env:"OLLAMA_URL" envDefault:"http://localhost:11434"`
	LLMChatModel         string `env:"LLM_CHAT_MODEL" envDefault:"qwen2.5:3b-instruct"`
	LLMChatAPIURL        string `env:"LLM_CHAT_API_URL"`
	BackupURL            string `env:"LLM_BACKUP_URL"`
	BackupKey            string `env:"LLM_BACKUP_KEY"`
	BackupModel          string `env:"LLM_BACKUP_MODEL"`
	LLMChatAPIKey        string `env:"LLM_CHAT_API_KEY"`
	LLMEmbedModel        string `env:"LLM_EMBED_MODEL" envDefault:"bge-m3"`
	RAGContextTokens     int    `env:"RAG_CONTEXT_TOKENS" envDefault:"8192"`
	RAGChunkRunes        int    `env:"RAG_CHUNK_RUNES" envDefault:"1500"`
	RAGChunkOverlapRunes int    `env:"RAG_CHUNK_OVERLAP_RUNES" envDefault:"150"`

	// Фоновые задачи (river): сколько выполняется одновременно.
	JobsMaxWorkers int `env:"JOBS_MAX_WORKERS" envDefault:"4"`
}

func Load() (Config, error) {
	cfg, err := env.ParseAs[Config]()
	if err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	if cfg.GenerationDailyBudget < 1 || cfg.GenerationGlobalConcurrent < 1 || cfg.GenerationGlobalConcurrent > 16 || cfg.GenerationTenantConcurrent < 1 || cfg.GenerationTenantConcurrent > cfg.GenerationGlobalConcurrent {
		return Config{}, fmt.Errorf("config: invalid generation limits")
	}
	if cfg.TelegramMode != "webhook" && cfg.TelegramMode != "polling" {
		return Config{}, fmt.Errorf("config: TG_MODE must be webhook or polling, got %q", cfg.TelegramMode)
	}
	// Telegram принимает вебхуки только на HTTPS-адрес.
	if cfg.TelegramMode == "webhook" && !strings.HasPrefix(cfg.PublicURL, "https://") {
		return Config{}, fmt.Errorf("config: TG_MODE=webhook требует PUBLIC_URL с https://, сейчас %q "+
			"(для локальной разработки используйте TG_MODE=polling)", cfg.PublicURL)
	}
	if strings.TrimSpace(cfg.TelegramBotToken) != "" && (!cfg.IsDev() || cfg.TelegramMode != "polling") {
		return Config{}, fmt.Errorf("config: TG_BOT_TOKEN предназначен для APP_ENV=dev и TG_MODE=polling")
	}
	if cfg.ConversationAutoClose < 0 || (cfg.ConversationAutoClose > 0 && cfg.ConversationAutoClose < time.Minute) {
		return Config{}, fmt.Errorf("config: CONVERSATION_AUTO_CLOSE должен быть 0 или не меньше 1m")
	}
	if cfg.RAGContextTokens < 4096 || cfg.RAGContextTokens > 65536 {
		return Config{}, fmt.Errorf("config: RAG_CONTEXT_TOKENS должен быть 4096..65536")
	}
	if cfg.RAGChunkRunes < 32 || cfg.RAGChunkRunes > 4000 || cfg.RAGChunkOverlapRunes < 0 || cfg.RAGChunkOverlapRunes >= cfg.RAGChunkRunes/2 {
		return Config{}, fmt.Errorf("config: размер чанка 32..4000 рун, перекрытие меньше половины размера")
	}
	return cfg, nil
}

func (c Config) IsDev() bool { return c.Env == "dev" }
