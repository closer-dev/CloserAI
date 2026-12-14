package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"closerai/internal/conversation/domain"
	"closerai/internal/kernel"
	"closerai/internal/kernel/channel"
)

func (r *memRepo) CurrentReturn(_ context.Context, c domain.Conversation) (domain.ReturnRequest, error) {
	f := r.returns[c.ID]
	f.Status = c.Status
	return f, nil
}
func (r *memRepo) LastSubmittedReturn(_ context.Context, c domain.Conversation) (domain.ReturnRequest, error) {
	var latest domain.ReturnRequest
	for id, f := range r.returns {
		owner := r.convs[id]
		if f.Step == domain.ReturnSubmitted && owner.BotID == c.BotID && owner.CustomerID == c.CustomerID && owner.TenantID == c.TenantID && f.Number > latest.Number {
			latest = f
			latest.Status = owner.Status
		}
	}
	return latest, nil
}
func (r *memRepo) SaveReturn(_ context.Context, c domain.Conversation, f domain.ReturnRequest) error {
	if f.Number == 0 {
		f.Number = int64(len(r.returns) + 1)
	}
	r.returns[c.ID] = f
	return nil
}
func (r *memRepo) DropReturnDraft(_ context.Context, c domain.Conversation) error {
	delete(r.returns, c.ID)
	return nil
}
func (r *memRepo) CurrentReturnPrompt(_ context.Context, c domain.Conversation) (domain.ReturnPrompt, error) {
	return r.prompts[c.ID], nil
}
func (r *memRepo) SaveReturnPrompt(_ context.Context, c domain.Conversation, p domain.ReturnPrompt) error {
	r.prompts[c.ID] = p
	return nil
}
func (r *memRepo) MarkReturnPromptDelivered(_ context.Context, c domain.Conversation, id int64) error {
	p := r.prompts[c.ID]
	if p.MessageID == id {
		p.Delivered = true
		r.prompts[c.ID] = p
	}
	return nil
}

func TestReturnFormStopsObsoleteRepliesAndRetriesDelivery(t *testing.T) {
	e := setup(t, "")
	ctx := context.Background()
	oldRAG := e.handleAndTask(t, "Каковы правила возврата?")
	first := e.handleAndTask(t, "Хочу вернуть товар")
	order := e.handleAndTask(t, "A-321")
	for _, task := range []ReplyTask{oldRAG, first} {
		require.NoError(t, e.svc.Reply(ctx, task))
	}
	require.Empty(t, e.sender.sent)
	e.sender.err = &channel.NotSent{Err: errors.New("explicit rejection")}
	require.Error(t, e.svc.Reply(ctx, order))
	e.sender.err = nil
	require.NoError(t, e.svc.Reply(ctx, order))
	require.NoError(t, e.svc.Reply(ctx, order))
	require.Len(t, e.sender.sent, 1)
	require.Contains(t, e.sender.sent[0].text, "причину")
	require.Empty(t, e.answers.asked)
}

func TestReturnDraftCancelAndValidation(t *testing.T) {
	e := setup(t, "")
	ctx := context.Background()
	reply := func(in string) string {
		task := e.handleAndTask(t, in)
		require.NoError(t, e.svc.Reply(ctx, task))
		return e.sender.sent[len(e.sender.sent)-1].text
	}
	require.Contains(t, reply("Как оформить возврат?"), "ответ на:")
	require.Contains(t, reply("/return"), "номер заказа")
	require.Contains(t, reply(confirmReturn), "номер заказа")
	require.Contains(t, reply("не помню номер"), "64")
	require.Contains(t, reply("№ АБ-93"), "причину")
	require.Contains(t, reply(strings.Repeat("р", 601)), "600")
	require.Contains(t, reply("Передумал"), "АБ-93")
	require.Contains(t, reply(editReason), "причину")
	require.Contains(t, reply("Другая причина"), "Другая причина")
	require.Contains(t, reply("Передумала"), "Заявка не отправлена")
	require.Empty(t, e.repo.returns)
	require.Contains(t, reply(confirmReturn), "Нет заявки")
	require.Len(t, e.answers.asked, 1)
}

func TestReturnNeedsDeliveredPreviewAndIgnoresLateEdits(t *testing.T) {
	e := setup(t, "")
	ctx := context.Background()
	ingest := func(text string, id int64) ReplyTask {
		require.NoError(t, e.svc.HandleIncoming(ctx, e.incoming(text, id)))
		return e.replies.tasks[len(e.replies.tasks)-1]
	}
	send := func(text string, id int64) ReplyTask {
		task := ingest(text, id)
		require.NoError(t, e.svc.Reply(ctx, task))
		return task
	}
	send("/return", 10)
	send("B-10", 11)
	ingest("Товар повреждён", 12)
	beforePreview := send(confirmReturn, 13)
	require.Equal(t, domain.ReturnReview, e.repo.returns[beforePreview.ConversationID].Step)
	send("Я ошибся, номер заказа B-12", 20)
	require.Contains(t, e.sender.sent[len(e.sender.sent)-1].text, "B-12")
	tasks := len(e.replies.tasks)
	ingest("/cancel", 19)
	require.Len(t, e.replies.tasks, tasks)
	confirmed := ingest(confirmReturn, 21)
	require.Equal(t, domain.ReturnSubmitted, e.repo.returns[confirmed.ConversationID].Step)
	e.sender.err = &channel.NotSent{Err: errors.New("explicit rejection")}
	require.Error(t, e.svc.Reply(ctx, confirmed))
	e.sender.err = nil
	require.NoError(t, e.svc.Reply(ctx, confirmed))
	require.Contains(t, e.sender.sent[len(e.sender.sent)-1].text, "принята")
	require.Empty(t, e.answers.asked)
}

func TestReturnUnknownDeliveryRequiresOperator(t *testing.T) {
	e := setup(t, "")
	ctx := context.Background()
	task := e.handleAndTask(t, "/return")
	e.sender.err = errors.New("network timeout after possible acceptance")
	require.ErrorIs(t, e.svc.Reply(ctx, task), ErrPermanent)
	require.Equal(t, kernel.StatusWaitingOperator, e.repo.convs[task.ConversationID].Status)
	e.sender.err = nil
	require.NoError(t, e.svc.Reply(ctx, task))
	require.Empty(t, e.sender.sent, "an ambiguous form delivery must never be automatically repeated")
}

func TestReturnIntentAndEscape(t *testing.T) {
	for _, q := range []string{"Хочу вернуть товар", "Я хочу оформить заявку на возврат.", "Мне нужно вернуть заказ", "Оформить возврат", returnButton} {
		require.Equal(t, "/return", returnAction(domain.Message{Text: q}), q)
	}
	for _, q := range []string{"Как оформить возврат?", "Не хочу вернуть товар", "Можно ли вернуть товар?", "Мне сказали «хочу вернуть товар»", "Хочу узнать, как вернуть товар", "Сколько стоит возврат?"} {
		require.Empty(t, returnAction(domain.Message{Text: q}), q)
	}
	e := setup(t, "")
	require.NoError(t, e.svc.Reply(context.Background(), e.handleAndTask(t, "/return")))
	task := e.handleAndTask(t, "Позовите, пожалуйста, оператора")
	require.NoError(t, e.svc.Reply(context.Background(), task))
	require.Empty(t, e.repo.returns)
	require.Contains(t, e.sender.sent[len(e.sender.sent)-1].text, "Подключаю специалиста")
}

func TestReturnActionMinimalPair(t *testing.T) {
	require.Empty(t, returnAction(domain.Message{Text: "Как оформить возврат?"}))
	require.Equal(t, "/return", returnAction(domain.Message{Text: "Оформи возврат"}))
}
