package llm

import (
	"context"
	"os"
	"testing"
	"time"
)

// Тест запускается явно: он обращается к настоящим локальным моделям.
func TestLiveOllama(t *testing.T) {
	address := os.Getenv("TEST_OLLAMA_URL")
	if address == "" {
		t.Skip("TEST_OLLAMA_URL не задан")
	}
	chatModel := os.Getenv("TEST_CHAT_MODEL")
	if chatModel == "" {
		chatModel = "qwen2.5:3b-instruct"
	}
	client, err := NewOllama(address, chatModel, "bge-m3")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	vectors, err := client.Embed(ctx, []string{"Какие условия возврата товара?", "Возврат товара в течение семи дней."})
	if err != nil || len(vectors) != 2 {
		t.Fatal("BGE-M3:", err)
	}
	text, err := client.Chat(ctx, []Message{{Role: RoleSystem, Content: "Отвечай кратко по-русски."}, {Role: RoleUser, Content: "В источнике указано: возврат товара в течение семи дней. Каков срок возврата?"}}, ChatOptions{Temperature: 0.1})
	if err != nil || text == "" {
		t.Fatal("Qwen:", err)
	}
	t.Logf("BGE-M3: %d векторов по %d чисел; Qwen: %s", len(vectors), len(vectors[0]), text)
}
