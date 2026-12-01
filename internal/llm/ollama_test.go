package llm

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Локальный httptest-сервер проверяет контракт HTTP без запуска настоящей модели:
// путь, JSON запроса, запрет обрезания и обработку отменённого контекста.
func TestEmbedHTTP(t *testing.T) {
	vector := make([]float32, EmbeddingDimensions)
	vector[0] = 1
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/embed" || r.Method != "POST" {
			t.Errorf("неверный запрос %s %s", r.Method, r.URL.Path)
		}
		var request struct {
			Model    string
			Input    []string
			Truncate *bool
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		if request.Model != "bge-m3" || len(request.Input) != 1 || request.Truncate == nil || *request.Truncate {
			t.Error("неверное тело запроса")
		}
		json.NewEncoder(w).Encode(map[string]any{"embeddings": [][]float32{vector}})
	}))
	defer server.Close()
	client, err := NewOllama(server.URL, "qwen", "bge-m3")
	if err != nil {
		t.Fatal(err)
	}
	vectors, err := client.Embed(context.Background(), []string{"Возврат"})
	if err != nil || len(vectors) != 1 || len(vectors[0]) != 1024 {
		t.Fatalf("%v %v", vectors, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := client.Embed(ctx, []string{"текст"}); err == nil {
		t.Fatal("отмена проигнорирована")
	}
}

// Повреждённый или ошибочный ответ сервиса не должен превратиться в успешный embedding.
func TestEmbedErrors(t *testing.T) {
	for _, test := range []struct {
		status int
		body   string
	}{
		{404, `{"error":"model missing"}`}, {500, `error`}, {200, `not json`},
		{200, `{"error":"failure"}`}, {200, `{"embeddings":[]}`}, {200, `{"embeddings":[[1,2]]}`},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(test.status); w.Write([]byte(test.body)) }))
		client, _ := NewOllama(server.URL, "qwen", "bge-m3")
		_, err := client.Embed(context.Background(), []string{"текст"})
		server.Close()
		if err == nil {
			t.Fatalf("принят ошибочный ответ %s", test.body)
		}
	}
	vector := make([]float32, 1024)
	if ValidateEmbedding(vector) == nil {
		t.Fatal("принят нулевой вектор")
	}
	vector[0] = float32(math.NaN())
	if ValidateEmbedding(vector) == nil {
		t.Fatal("принят NaN")
	}
	vector[0] = float32(math.Inf(1))
	if ValidateEmbedding(vector) == nil {
		t.Fatal("принят Inf")
	}
}

// Проверяем, что частичный ответ или остановка по лимиту не выдаются за завершённую генерацию.
func TestChatHTTP(t *testing.T) {
	for _, body := range []string{
		`{"done":true,"message":{"role":"assistant","content":"Ответ"}}`,
		`{"done":false,"message":{"content":"Ответ"}}`,
		`{"done":true,"done_reason":"length","message":{"content":"Обрезан"}}`,
		`{"done":true,"message":{"content":""}}`,
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var request struct {
				Stream   *bool
				Messages []Message
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Error(err)
			}
			if r.URL.Path != "/api/chat" || request.Stream == nil || *request.Stream || len(request.Messages) != 1 {
				t.Error("неверный chat-запрос")
			}
			w.Write([]byte(body))
		}))
		client, _ := NewOllama(server.URL, "qwen", "bge-m3")
		answer, err := client.Chat(context.Background(), []Message{{Role: RoleUser, Content: "Вопрос"}}, ChatOptions{})
		server.Close()
		if body == `{"done":true,"message":{"role":"assistant","content":"Ответ"}}` {
			if err != nil || answer != "Ответ" {
				t.Fatal(answer, err)
			}
		} else if err == nil {
			t.Fatal("принят незавершённый ответ")
		}
	}
}
