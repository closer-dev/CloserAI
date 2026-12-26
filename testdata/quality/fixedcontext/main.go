// Command fixedcontext measures generation and handoff decisions with a constant
// corpus. No expected answer, target file or label is passed to the assistant.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"log"
	"os"
	"time"

	"closerai/internal/kernel"
	"closerai/internal/platform/llm"
	"closerai/internal/platform/llm/ollama"
	"closerai/internal/rag"
	"github.com/google/uuid"
)

type corpus []kernel.Source

func (c corpus) Search(context.Context, uuid.UUID, kernel.KnowledgeScope, string, []float32) ([]kernel.Source, error) {
	return append([]kernel.Source(nil), c...), nil
}
func constantVector(_ context.Context, texts []string) ([][]float32, error) {
	vs := make([][]float32, len(texts))
	for i := range texts {
		vs[i] = make([]float32, 1024)
		vs[i][0] = 1
	}
	return vs, nil
}
func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func main() {
	const model = "qwen3:1.7b"
	chat, err := ollama.New(ollama.Config{URL: "http://127.0.0.1:11434", ChatModel: model, EmbedModel: "unused"})
	check(err)
	var docs corpus
	for i, name := range []string{"delivery.txt", "returns.md"} {
		data, err := os.ReadFile("testdata/manual/" + name)
		check(err)
		docs = append(docs, kernel.Source{DocumentID: uuid.New(), ChunkID: int64(i + 1), Title: name, Content: string(data), Similarity: 1})
	}
	svc := rag.New(docs, llm.Fake{ChatFunc: chat.Chat, EmbedFunc: constantVector}, 8192)
	f, err := os.Open("testdata/quality/support-cases.jsonl")
	check(err)
	defer f.Close()
	scanner := bufio.NewScanner(f)
	enc := json.NewEncoder(os.Stdout)
	tenant := uuid.New()
	for scanner.Scan() {
		var q struct {
			ID, Question string
			History      []rag.Turn
		}
		check(json.Unmarshal(scanner.Bytes(), &q))
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		start := time.Now()
		result, err := svc.Answer(ctx, rag.Request{TenantID: tenant, Question: q.Question, History: q.History, Threshold: 0.5, SystemPrompt: "/no_think"})
		ms := time.Since(start).Milliseconds()
		cancel()
		check(err)
		var cited []string
		for _, s := range result.Cited {
			cited = append(cited, s.Title)
		}
		check(enc.Encode(map[string]any{"id": q.ID, "answer": result.Text, "ms": ms, "handoff": result.Handoff, "reason": result.Reason, "detail": result.Detail, "stage": result.FailureStage, "cited": cited, "usage": result.Usage, "model": model}))
	}
	check(scanner.Err())
}
