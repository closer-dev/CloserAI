package app

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"closerai/internal/conversation/domain"
	"closerai/internal/kernel"
	"closerai/internal/kernel/channel"
)

func TestSupportMenuAndHandoffCancellation(t *testing.T) {
	e := setup(t, "")
	ctx := context.Background()
	start := e.handleAndTask(t, "/start")
	require.NoError(t, e.svc.Reply(ctx, start))
	require.True(t, e.sender.presentations[0].BoldHeading)
	require.Contains(t, e.sender.presentations[0].Keyboard[0], domain.ButtonFAQ)

	handoff := e.handleAndTask(t, domain.ButtonOperator)
	require.NoError(t, e.svc.Reply(ctx, handoff))
	require.Equal(t, kernel.StatusWaitingOperator, e.repo.convs[start.ConversationID].Status)
	require.Contains(t, e.sender.presentations[1].Keyboard[0], domain.ButtonCancel)
	require.Empty(t, e.answers.asked)

	status := e.handleAndTask(t, "/status")
	require.NoError(t, e.svc.Reply(ctx, status))
	require.Contains(t, e.sender.sent[2].text, "Ожидаем специалиста")
	require.Contains(t, e.sender.sent[2].text, strings.ToUpper(start.ConversationID.String()[:8]))

	cancellation := e.handleAndTask(t, domain.ButtonCancel)
	require.NoError(t, e.svc.Reply(ctx, cancellation))
	require.Equal(t, kernel.StatusBot, e.repo.convs[start.ConversationID].Status)
	require.Contains(t, e.sender.sent[3].text, "Вызов отменён")
	require.Contains(t, e.sender.presentations[3].Keyboard[0], domain.ButtonFAQ)
	require.NoError(t, e.svc.Reply(ctx, e.handleAndTask(t, "Когда доставят заказ?")))
	require.Len(t, e.answers.asked, 1)
}

func TestCancelRespectsAnOperatorWhoAlreadyTookTheTicket(t *testing.T) {
	e := setup(t, "")
	ctx := context.Background()
	task := e.handleAndTask(t, "/cancel")
	conversation := e.repo.convs[task.ConversationID]
	conversation.Status = kernel.StatusOperator
	e.repo.convs[task.ConversationID] = conversation

	require.NoError(t, e.svc.Reply(ctx, task))
	require.Equal(t, kernel.StatusOperator, e.repo.convs[task.ConversationID].Status)
	require.Contains(t, e.sender.sent[0].text, "Специалист уже ведёт обращение")
}

func TestFAQShortcutsUseTheKnowledgeBase(t *testing.T) {
	e := setup(t, "")
	e.svc.demoFAQ = true
	ctx := context.Background()

	require.NoError(t, e.svc.Reply(ctx, e.handleAndTask(t, domain.ButtonFAQ)))
	require.Contains(t, e.sender.presentations[0].Keyboard[1], returnsButton)
	require.Contains(t, e.sender.presentations[0].Keyboard[2], channel.TestFilesButton)
	require.Contains(t, e.sender.sent[0].text, "С какой суммы")
	require.NoError(t, e.svc.Reply(ctx, e.handleAndTask(t, returnsButton)))
	require.Len(t, e.answers.asked, 1)
	require.Contains(t, e.answers.asked[0].Question, "срок")
	require.Contains(t, e.answers.asked[0].Question, "возврат")
}
