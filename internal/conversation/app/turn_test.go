package app

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"closerai/internal/conversation/domain"
	"closerai/internal/kernel"
)

func (r *memRepo) QueueQuestion(_ context.Context, _, _ uuid.UUID, id int64, quote string) error {
	for i, m := range r.messages {
		if m.ID == id {
			r.messages[i].QuotedAnswer = quote
		}
	}
	r.pending[id] = true
	return nil
}

func (r *memRepo) Pending(_ context.Context, _, conv uuid.UUID, limit int) ([]domain.Message, error) {
	var result []domain.Message
	for _, m := range r.messages {
		if m.ConversationID == conv && r.pending[m.ID] {
			result = append(result, m)
			if len(result) == limit {
				break
			}
		}
	}
	return result, nil
}

func (r *memRepo) FinishQuestions(_ context.Context, _, conv uuid.UUID, ids []int64) error {
	if ids == nil {
		for _, m := range r.messages {
			if m.ConversationID == conv {
				delete(r.pending, m.ID)
			}
		}
	} else {
		for _, id := range ids {
			delete(r.pending, id)
		}
	}
	return nil
}

func (f *fakeAnswers) AnswerSeries(_ context.Context, _ AnswerRequest, texts []string) ([]kernel.ReplyPart, error) {
	var parts []kernel.ReplyPart
	for i, q := range texts {
		parts = append(parts, kernel.ReplyPart{Messages: []int{i + 1}, Text: q})
	}
	return parts, nil
}

func TestTurnTargetsOriginalTelegramMessagesAndSkipsReplayedJobs(t *testing.T) {
	e := setup(t, "")
	ctx := context.Background()
	require.NoError(t, e.svc.HandleIncoming(ctx, e.incoming("Как вернуть товар?", 18)))
	require.NoError(t, e.svc.HandleIncoming(ctx, e.incoming("Когда доставка?", 16)))
	for _, task := range e.replies.tasks {
		require.NoError(t, e.svc.Reply(ctx, task))
	}
	require.Len(t, e.sender.sent, 2)
	require.EqualValues(t, 16, e.sender.presentations[0].ReplyTo)
	require.EqualValues(t, 18, e.sender.presentations[1].ReplyTo)
	require.Empty(t, e.repo.pending)
}

type scriptedAnswers struct {
	single func(context.Context, AnswerRequest) (Answer, error)
	series func(context.Context, AnswerRequest, []string) ([]kernel.ReplyPart, error)
}

func (f scriptedAnswers) Answer(c context.Context, r AnswerRequest) (Answer, error) {
	return f.single(c, r)
}
func (f scriptedAnswers) AnswerSeries(c context.Context, r AnswerRequest, q []string) ([]kernel.ReplyPart, error) {
	return f.series(c, r, q)
}

func TestStaleHandoffDiscardedEvenWhenAnotherInstanceAcceptsCorrection(t *testing.T) {
	e := setup(t, "")
	ctx := context.Background()
	task := e.handleAndTask(t, "Когда доставка?")
	other, err := NewService(Deps{Repo: e.repo, Tx: fakeTx{}, Events: e.events, Replies: e.replies, Answers: e.answers, Bots: fakeBots{}, Sender: e.sender})
	require.NoError(t, err)
	e.svc.answers = scriptedAnswers{single: func(context.Context, AnswerRequest) (Answer, error) {
		require.NoError(t, other.HandleIncoming(ctx, e.incoming("В Казань", 2)))
		return Answer{Text: "устарело", Handoff: true}, nil
	}, series: func(_ context.Context, _ AnswerRequest, texts []string) ([]kernel.ReplyPart, error) {
		require.Equal(t, []string{"Когда доставка?", "В Казань"}, texts)
		return []kernel.ReplyPart{{Messages: []int{1, 2}, Text: "Ответ с уточнением"}}, nil
	}}
	require.NoError(t, e.svc.Reply(ctx, task))
	require.Len(t, e.sender.sent, 1)
	require.Equal(t, "Ответ с уточнением", e.sender.sent[0].text)
	require.EqualValues(t, 1, e.sender.presentations[0].ReplyTo)
	require.Equal(t, kernel.StatusBot, e.repo.convs[task.ConversationID].Status)
}

func TestFullTurnFinishesWhileMoreMessagesArrive(t *testing.T) {
	e := setup(t, "")
	ctx := context.Background()
	var task ReplyTask
	for _, q := range []string{"Первый?", "Ещё вопрос?", "Уточнение", "Четвёртый?"} {
		task = e.handleAndTask(t, q)
	}
	e.svc.answers = scriptedAnswers{series: func(c context.Context, _ AnswerRequest, q []string) ([]kernel.ReplyPart, error) {
		require.Len(t, q, 4)
		require.NoError(t, e.svc.HandleIncoming(ctx, e.incoming("Пятый вопрос", 99)))
		require.NoError(t, c.Err())
		return []kernel.ReplyPart{{Messages: []int{1, 3}, Text: "Первая тема"}, {Messages: []int{2}, Text: "Вторая тема"}, {Messages: []int{4}, Handoff: true}}, nil
	}, single: func(_ context.Context, r AnswerRequest) (Answer, error) {
		require.Equal(t, "Пятый вопрос", r.Question)
		return Answer{Text: "Пятый ответ"}, nil
	}}
	require.NoError(t, e.svc.Reply(ctx, task))
	require.Len(t, e.sender.sent, 4)
	require.Contains(t, e.sender.sent[2].text, "/operator")
	require.EqualValues(t, 99, e.sender.presentations[3].ReplyTo)
	require.Empty(t, e.repo.pending)
}

func TestQuotedAnswerAndCourtesy(t *testing.T) {
	e := setup(t, "")
	ctx := context.Background()
	m := e.incoming("А позже?", 81)
	m.QuotedAnswer = "Заказ хранится три дня."
	require.NoError(t, e.svc.HandleIncoming(ctx, m))
	require.NoError(t, e.svc.Reply(ctx, e.replies.tasks[0]))
	require.Equal(t, m.QuotedAnswer, e.answers.asked[0].History[0].Text)
	for _, text := range []string{"Спасибо!", "Добрый день"} {
		require.NoError(t, e.svc.Reply(ctx, e.handleAndTask(t, text)))
	}
	require.Len(t, e.answers.asked, 1)
	require.Len(t, e.sender.sent, 3)
}

type episodeRecorder struct {
	Support
	gaps     []string
	episodes []kernel.Episode
}

func (r *episodeRecorder) Gap(_ context.Context, _ kernel.SupportChat, _ int64, text, reason string) error {
	r.gaps = append(r.gaps, text+"/"+reason)
	return nil
}
func (r *episodeRecorder) Episode(_ context.Context, _ kernel.SupportChat, e kernel.Episode) error {
	r.episodes = append(r.episodes, e)
	return nil
}
func TestMixedSeriesGapWithoutQueue(t *testing.T) {
	e := setup(t, "")
	ctx := context.Background()
	task := e.handleAndTask(t, "Сколько стоит доставка?")
	e.handleAndTask(t, "А хранение можно продлить?")
	events := &episodeRecorder{}
	e.svc.support = events
	e.svc.answers = scriptedAnswers{series: func(context.Context, AnswerRequest, []string) ([]kernel.ReplyPart, error) {
		return []kernel.ReplyPart{{Messages: []int{1}, Text: "349 ₽"}, {Messages: []int{2}, Handoff: true, Reason: "no_relevant_context", Detail: "no_answer"}}, nil
	}}
	for range 2 {
		require.NoError(t, e.svc.Reply(ctx, task))
	}
	require.Len(t, e.sender.sent, 2)
	require.Equal(t, "349 ₽", e.sender.sent[0].text)
	require.Contains(t, e.sender.sent[1].text, "/operator")
	require.Equal(t, kernel.StatusBot, e.repo.convs[task.ConversationID].Status)
	require.Equal(t, []string{"А хранение можно продлить?/no_relevant_context"}, events.gaps)
	require.Len(t, events.episodes, 2)
	require.True(t, events.episodes[1].Unresolved)
	require.False(t, events.episodes[1].Queued)
}
