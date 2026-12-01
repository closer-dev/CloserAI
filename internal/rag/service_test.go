package rag

import (
	"context"
	"errors"
	"testing"

	"closerai/internal/knowledge"
	"closerai/internal/llm"
	"github.com/google/uuid"
)

// modelStub возвращает заранее заданный ответ и запоминает обращения к Chat.
// Так тест проверяет сборку промпта и отсутствие генерации без источников, не качество модели.
type modelStub struct {
	calls    int
	reply    string
	err      error
	messages []llm.Message
}

func (m *modelStub) Embed(context.Context, []string) ([][]float32, error) {
	vector := make([]float32, 1024)
	vector[0] = 1
	return [][]float32{vector}, m.err
}
func (m *modelStub) Chat(_ context.Context, messages []llm.Message, _ llm.ChatOptions) (string, error) {
	m.calls++
	m.messages = messages
	return m.reply, m.err
}

// searchStub позволяет задать найденные источники и проверить передачу tenant в поиск.
type searchStub struct {
	tenant  uuid.UUID
	sources []knowledge.Source
}

func (s *searchStub) Search(_ context.Context, tenant uuid.UUID, _ string, _ []float32, _ int, _ float64) ([]knowledge.Source, error) {
	s.tenant = tenant
	return s.sources, nil
}

func TestAsk(t *testing.T) {
	tenant := uuid.New()
	search := &searchStub{}
	model := &modelStub{reply: "Ответ [1]"}
	service := NewService(search, model)
	answer, err := service.Ask(context.Background(), tenant, "Какие условия возврата?")
	if err != nil || !answer.NeedsOperator || model.calls != 0 || search.tenant != tenant {
		t.Fatal(answer, err)
	}
	search.sources = []knowledge.Source{{Content: "Возврат в течение 7 дней."}}
	answer, err = service.Ask(context.Background(), tenant, "Какие условия возврата?")
	if err != nil || answer.NeedsOperator || len(answer.Sources) != 1 || model.calls != 1 {
		t.Fatal(answer, err)
	}
	if model.messages[0].Role != llm.RoleSystem || model.messages[1].Role != llm.RoleUser {
		t.Fatal("неверные роли")
	}
	model.reply = "NEED_OPERATOR"
	answer, err = service.Ask(context.Background(), tenant, "Вопрос")
	if err != nil || !answer.NeedsOperator {
		t.Fatal(answer, err)
	}
	model.err = errors.New("недоступна модель")
	if _, err := service.Ask(context.Background(), tenant, "Вопрос"); err == nil {
		t.Fatal("скрыта ошибка модели")
	}
	if _, err := service.Ask(context.Background(), uuid.Nil, "Вопрос"); err == nil {
		t.Fatal("принят пустой tenant")
	}
}
