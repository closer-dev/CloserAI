package app

import (
	"context"
	"errors"
	"testing"

	"closerai/internal/kernel"
	"closerai/internal/kernel/channel"
	"github.com/stretchr/testify/require"
)

func TestRestartAfterSendBeforePersistenceDoesNotResend(t *testing.T) {
	e := setup(t, "")
	ctx := context.Background()
	task := e.handleAndTask(t, "Когда доставка?")
	e.repo.failAdd = errors.New("database disconnected after Telegram accepted the message")
	require.Error(t, e.svc.Reply(ctx, task))
	require.Len(t, e.sender.sent, 1)
	e.repo.failAdd = nil
	// A new process has no activeTurns or memory of the previous send.
	other, err := NewService(Deps{Repo: e.repo, Tx: fakeTx{}, Events: e.events, Replies: e.replies, Answers: e.answers, Bots: fakeBots{}, Sender: e.sender})
	require.NoError(t, err)
	_ = other.Reply(ctx, task)
	require.Len(t, e.sender.sent, 1, "an ambiguous send must be reconciled, never blindly repeated")
	require.Equal(t, kernel.StatusWaitingOperator, e.repo.convs[task.ConversationID].Status)
}

func TestConfirmedTelegramRejectionCanRetry(t *testing.T) {
	e := setup(t, "")
	ctx := context.Background()
	task := e.handleAndTask(t, "Когда доставка?")
	e.sender.err = &channel.RateLimit{}
	require.Error(t, e.svc.Reply(ctx, task))
	e.sender.err = nil
	require.NoError(t, e.svc.Reply(ctx, task))
	require.Len(t, e.sender.sent, 1)
}

func TestOperatorTakeAndReleaseDuringGenerationDiscardsOldAnswer(t *testing.T) {
	e := setup(t, "")
	ctx := context.Background()
	task := e.handleAndTask(t, "Когда доставка?")
	e.svc.answers = scriptedAnswers{single: func(context.Context, AnswerRequest) (Answer, error) {
		// Ownership changed twice while this generation was running.
		c := e.repo.convs[task.ConversationID]
		c.Status = kernel.StatusWaitingOperator
		e.repo.convs[c.ID] = c
		require.NoError(t, e.repo.FinishQuestions(ctx, e.tenant, c.ID, nil))
		c.Status = kernel.StatusBot
		e.repo.convs[c.ID] = c
		return Answer{Text: "устаревший ответ"}, nil
	}}
	require.NoError(t, e.svc.Reply(ctx, task))
	require.Empty(t, e.sender.sent)
}
