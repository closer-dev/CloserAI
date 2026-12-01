// Команда для локальной проверки backend. Это инструмент администратора с прямым доступом к БД.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"closerai/internal/knowledge"
	"closerai/internal/llm"
	"closerai/internal/platform/db"
	"closerai/internal/rag"
	"github.com/google/uuid"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run собирает зависимости и выполняет одно выбранное действие.
// Настройки читаются из окружения процесса; файл .env автоматически не загружается.
func run() error {
	action := flag.String("action", "ask", "migrate | index | ask | embed")
	tenant := flag.String("tenant", "", "UUID существующей компании")
	document := flag.String("document", "", "UUID документа для повторной индексации")
	filename := flag.String("file", "", "Путь к TXT, MD или DOCX")
	question := flag.String("question", "", "Текст вопроса или текста для embed")
	flag.Parse()
	// Ctrl+C, SIGTERM или общий таймаут отменяют запросы к БД и Ollama через один контекст.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	switch *action {
	case "migrate", "index", "ask", "embed":
		// Все допустимые команды перечислены здесь.
	default:
		return fmt.Errorf("неизвестное действие %q", *action)
	}
	model, err := llm.NewOllama(env("OLLAMA_URL", "http://localhost:11434"), env("LLM_CHAT_MODEL", "qwen2.5:3b-instruct"), env("LLM_EMBED_MODEL", "bge-m3"))
	if err != nil {
		return err
	}
	if *action == "embed" {
		// Проверка модели доступна без PostgreSQL, поэтому выполняется до подключения к БД.
		vectors, err := model.Embed(ctx, []string{*question})
		if err != nil {
			return err
		}
		return printJSON(map[string]any{"dimensions": len(vectors[0]), "vector": vectors[0]})
	}
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		return fmt.Errorf("задайте DATABASE_URL")
	}
	pool, err := db.Connect(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	if *action == "migrate" {
		return db.Migrate(ctx, pool)
	}
	// Это локальная административная команда. В будущем HTTP API tenant должен
	// поступать из проверенной сессии, а не из произвольного параметра пользователя.
	tenantID, err := uuid.Parse(*tenant)
	if err != nil || tenantID == uuid.Nil {
		return fmt.Errorf("нужен -tenant с ненулевым UUID")
	}
	service := knowledge.NewService(pool, model, model.EmbedModel())
	if *action == "index" {
		return indexDocument(ctx, service, tenantID, *document, *filename)
	}
	// После проверки допустимых действий и ранних возвратов остаётся только ask.
	answer, err := rag.NewService(service, model).Ask(ctx, tenantID, *question)
	if err != nil {
		return err
	}
	return printJSON(answer)
}

// indexDocument читает локальный файл и передаёт его сервису индексации.
// Разбор флагов и создание подключений остаются в run.
func indexDocument(ctx context.Context, service *knowledge.Service, tenantID uuid.UUID, document, filename string) error {
	// Без -document создаётся новый документ. С UUID заменяется существующий,
	// причём принадлежность компании повторно проверяется внутри IndexFile.
	documentID := uuid.Nil
	if document != "" {
		parsedID, err := uuid.Parse(document)
		if err != nil || parsedID == uuid.Nil {
			return fmt.Errorf("неверный -document")
		}
		documentID = parsedID
	}
	file, err := os.Open(filename)
	if err != nil {
		return err
	}
	defer file.Close()
	// Дополнительный байт нужен для обнаружения превышения размера без чтения всего файла.
	data, err := io.ReadAll(io.LimitReader(file, knowledge.MaxFileBytes+1))
	if err != nil {
		return err
	}
	result, err := service.IndexFile(ctx, tenantID, documentID, filename, filepath.Base(filename), data)
	if err != nil {
		return err
	}
	return printJSON(result)
}

func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func printJSON(value any) error {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}
