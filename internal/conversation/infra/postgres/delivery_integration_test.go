package postgres_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"closerai/internal/conversation/app"
	"closerai/internal/conversation/domain"
	convjobs "closerai/internal/conversation/infra/jobs"
	"closerai/internal/conversation/infra/postgres"
	"closerai/internal/kernel"
	"closerai/internal/kernel/channel"
	"closerai/internal/platform/db"
	"closerai/internal/platform/eventbus"
	"closerai/internal/platform/jobs"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertest"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/require"
)

type deliverySender struct {
	calls atomic.Int32
	send  func(context.Context, string, channel.Presentation) error
}

func (*deliverySender) Typing(context.Context, uuid.UUID, int64) {}
func (s *deliverySender) Send(ctx context.Context, _ uuid.UUID, _ int64, text string, p channel.Presentation) (int64, error) {
	n := s.calls.Add(1)
	if s.send != nil {
		if err := s.send(ctx, text, p); err != nil {
			return 0, err
		}
	}
	return 10000 + int64(n), nil
}

type deliveryAnswers struct {
	answer func(context.Context, app.AnswerRequest) (app.Answer, error)
	series func(context.Context, app.AnswerRequest, []string) ([]kernel.ReplyPart, error)
}

func (a deliveryAnswers) Answer(ctx context.Context, r app.AnswerRequest) (app.Answer, error) {
	if a.answer != nil {
		return a.answer(ctx, r)
	}
	return app.Answer{Text: "answer: " + r.Question}, nil
}
func (a deliveryAnswers) AnswerSeries(ctx context.Context, r app.AnswerRequest, q []string) ([]kernel.ReplyPart, error) {
	if a.series != nil {
		return a.series(ctx, r, q)
	}
	parts := make([]kernel.ReplyPart, len(q))
	for i := range q {
		parts[i] = kernel.ReplyPart{Messages: []int{i + 1}, Text: "answer: " + q[i]}
	}
	return parts, nil
}

type deliveryBots struct{}

func (deliveryBots) Greeting(context.Context, uuid.UUID, uuid.UUID) (string, error) {
	return "hello", nil
}

type noReplies struct{}

func (noReplies) ScheduleReply(context.Context, app.ReplyTask) error { return nil }

type rejectReplies struct{}

func (rejectReplies) ScheduleReply(context.Context, app.ReplyTask) error {
	return errors.New("queue unavailable")
}

type deliveryEnv struct {
	pool        *pgxpool.Pool
	repo        *postgres.Repository
	tenant, bot uuid.UUID
	sender      *deliverySender
	svc         *app.Service
	scheduler   app.ReplyScheduler
}

func newDeliveryEnv(t *testing.T) *deliveryEnv {
	t.Helper()
	pool, repo := setup(t)
	tenant, bot := newBot(t, pool)
	ctx := context.Background()
	require.NoError(t, jobs.Migrate(ctx, pool))
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	queue := jobs.New(pool, logger, jobs.Config{}) // Insert only: tests drive jobs deterministically.
	require.NoError(t, queue.Start(ctx))
	t.Cleanup(func() {
		_, err := pool.Exec(context.Background(), "DELETE FROM river_job WHERE args->>'tenant_id'=$1", tenant.String())
		require.NoError(t, err)
	})
	e := &deliveryEnv{pool: pool, repo: repo, tenant: tenant, bot: bot, sender: &deliverySender{}, scheduler: convjobs.ReplyScheduler{Queue: queue}}
	e.svc = e.service(t, deliveryAnswers{}, db.NewTxManager(pool), repo)
	return e
}
func (e *deliveryEnv) service(t *testing.T, a deliveryAnswers, tx app.TxManager, repo domain.Repository) *app.Service {
	t.Helper()
	s, err := app.NewService(app.Deps{Repo: repo, Tx: tx, Events: eventbus.New(slog.Default()), Replies: e.scheduler, Answers: a, Bots: deliveryBots{}, Sender: e.sender})
	require.NoError(t, err)
	return s
}
func (e *deliveryEnv) incoming(text string, id int64) app.Incoming {
	return app.Incoming{TenantID: e.tenant, BotID: e.bot, Customer: app.CustomerProfile{TgUserID: 42}, ChatID: 42, TgMessageID: id, Text: text}
}
func (e *deliveryEnv) task(t *testing.T, id int64) app.ReplyTask {
	t.Helper()
	var task app.ReplyTask
	task.TenantID = e.tenant
	require.NoError(t, e.pool.QueryRow(context.Background(), `SELECT m.conversation_id,m.id FROM messages m JOIN conversations c ON c.id=m.conversation_id WHERE c.tenant_id=$1 AND c.bot_id=$2 AND m.tg_message_id=$3 AND m.sender='customer'`, e.tenant, e.bot, id).Scan(&task.ConversationID, &task.MessageID))
	return task
}
func (e *deliveryEnv) operator(t *testing.T) kernel.Identity {
	t.Helper()
	id := kernel.Identity{TenantID: e.tenant, UserID: uuid.New(), Role: kernel.RoleOperator}
	_, err := e.pool.Exec(context.Background(), `INSERT INTO users(id,tenant_id,email,password_hash,role) VALUES($1,$2,$3,'unused','operator')`, id.UserID, e.tenant, id.UserID.String()+"@example.com")
	require.NoError(t, err)
	return id
}
func await[T any](t *testing.T, c <-chan T) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(30 * time.Second):
		t.Fatal("synchronization deadline exceeded")
		var zero T
		return zero
	}
}

func TestDeliveryAtomicInboxAndQueue(t *testing.T) {
	e := newDeliveryEnv(t)
	ctx := context.Background()
	// A rejected enqueue must roll back the receipt, message and pending question.
	broken, err := app.NewService(app.Deps{Repo: e.repo, Tx: db.NewTxManager(e.pool), Events: eventbus.New(slog.Default()), Replies: rejectReplies{}, Answers: deliveryAnswers{}, Bots: deliveryBots{}, Sender: e.sender})
	require.NoError(t, err)
	require.Error(t, broken.HandleIncoming(ctx, e.incoming("first?", 7)))
	var n int
	require.NoError(t, e.pool.QueryRow(ctx, "SELECT count(*) FROM received_telegram_messages WHERE bot_id=$1", e.bot).Scan(&n))
	require.Zero(t, n)
	start := make(chan struct{})
	results := make(chan error, 8)
	for range 8 {
		go func() { <-start; results <- e.svc.HandleIncoming(ctx, e.incoming("first?", 7)) }()
	}
	close(start)
	for range 8 {
		require.NoError(t, await(t, results))
	}
	task := e.task(t, 7)
	require.NoError(t, e.pool.QueryRow(ctx, "SELECT count(*) FROM river_job WHERE args->>'tenant_id'=$1", e.tenant.String()).Scan(&n))
	require.Equal(t, 1, n)
	require.NoError(t, e.pool.QueryRow(ctx, "SELECT count(*) FROM messages WHERE conversation_id=$1 AND sender='customer'", task.ConversationID).Scan(&n))
	require.Equal(t, 1, n)
	require.NoError(t, e.svc.Close(ctx, kernel.Identity{TenantID: e.tenant, Role: kernel.RoleOwner, UserID: e.operator(t).UserID}, task.ConversationID))
	require.NoError(t, e.svc.HandleIncoming(ctx, e.incoming("first?", 7)))
	require.NoError(t, e.pool.QueryRow(ctx, "SELECT count(*) FROM conversations WHERE tenant_id=$1", e.tenant).Scan(&n))
	require.Equal(t, 1, n, "a replay must not reopen a closed conversation")
}

func TestDeliveryLateGenerationAndIndependentConversations(t *testing.T) {
	e := newDeliveryEnv(t)
	ctx := context.Background()
	require.NoError(t, e.svc.HandleIncoming(ctx, e.incoming("first?", 18)))
	task := e.task(t, 18)
	started := make(chan context.Context, 1)
	release := make(chan struct{})
	done := make(chan error, 1)
	a := deliveryAnswers{answer: func(c context.Context, r app.AnswerRequest) (app.Answer, error) {
		if r.ConversationID == task.ConversationID {
			started <- c
			<-release
			return app.Answer{Text: "stale answer"}, nil
		}
		return app.Answer{Text: "independent answer"}, nil
	}, series: func(_ context.Context, _ app.AnswerRequest, q []string) ([]kernel.ReplyPart, error) {
		require.Equal(t, []string{"earlier?", "first?"}, q)
		return []kernel.ReplyPart{{Messages: []int{1, 2}, Text: "updated answer"}}, nil
	}}
	svc := e.service(t, a, db.NewTxManager(e.pool), e.repo)
	go func() { done <- svc.Reply(ctx, task) }()
	generation := await(t, started)
	// A different conversation finishes without cancelling the first one.
	in := e.incoming("independent?", 55)
	in.ChatID = 99
	in.Customer.TgUserID = 99
	require.NoError(t, svc.HandleIncoming(ctx, in))
	require.NoError(t, svc.Reply(ctx, e.task(t, 55)))
	require.NoError(t, generation.Err())
	// Telegram IDs arrive in reverse order. A late successful model response
	// ignores cancellation deliberately and must still never reach Telegram.
	require.NoError(t, svc.HandleIncoming(ctx, e.incoming("earlier?", 16)))
	require.ErrorIs(t, generation.Err(), context.Canceled)
	close(release)
	require.NoError(t, await(t, done))
	require.EqualValues(t, 2, e.sender.calls.Load())
	var texts []string
	rows, err := e.pool.Query(ctx, "SELECT text FROM messages WHERE conversation_id=$1 AND sender='bot' ORDER BY id", task.ConversationID)
	require.NoError(t, err)
	for rows.Next() {
		var text string
		require.NoError(t, rows.Scan(&text))
		texts = append(texts, text)
	}
	rows.Close()
	require.NoError(t, rows.Err())
	require.Equal(t, []string{"updated answer"}, texts)
}

func TestDeliveryOperatorTakeRaceAndGeneration(t *testing.T) {
	e := newDeliveryEnv(t)
	ctx := context.Background()
	require.NoError(t, e.svc.HandleIncoming(ctx, e.incoming("question?", 1)))
	task := e.task(t, 1)
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	done := make(chan error, 1)
	svc := e.service(t, deliveryAnswers{answer: func(context.Context, app.AnswerRequest) (app.Answer, error) {
		started <- struct{}{}
		<-release
		return app.Answer{Text: "stale"}, nil
	}}, db.NewTxManager(e.pool), e.repo)
	go func() { done <- svc.Reply(ctx, task) }()
	await(t, started)
	a, b := e.operator(t), e.operator(t)
	results := make(chan error, 2)
	start := make(chan struct{})
	for _, actor := range []kernel.Identity{a, b} {
		go func() { <-start; results <- e.svc.Take(ctx, actor, task.ConversationID) }()
	}
	close(start)
	x, y := await(t, results), await(t, results)
	if x == nil {
		require.ErrorIs(t, y, domain.ErrConflict)
	} else {
		require.ErrorIs(t, x, domain.ErrConflict)
		require.NoError(t, y)
	}
	c, err := e.repo.GetConversation(ctx, e.tenant, task.ConversationID)
	require.NoError(t, err)
	require.Equal(t, kernel.StatusOperator, c.Status)
	owner := kernel.Identity{TenantID: e.tenant, UserID: c.AssignedUserID.UUID, Role: kernel.RoleOwner}
	// Even take -> release before generation returns must invalidate the turn.
	require.NoError(t, e.svc.Release(ctx, owner, c.ID))
	close(release)
	require.NoError(t, await(t, done))
	require.Zero(t, e.sender.calls.Load())
	pending, err := e.repo.Pending(ctx, e.tenant, c.ID, 10)
	require.NoError(t, err)
	require.Empty(t, pending)
}

func TestDeliveryMessageAtSendBoundary(t *testing.T) {
	e := newDeliveryEnv(t)
	ctx := context.Background()
	require.NoError(t, e.svc.HandleIncoming(ctx, e.incoming("first?", 1)))
	task := e.task(t, 1)
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	done := make(chan error, 1)
	e.sender.send = func(context.Context, string, channel.Presentation) error {
		if e.sender.calls.Load() == 1 {
			started <- struct{}{}
			<-release
		}
		return nil
	}
	go func() { done <- e.svc.Reply(ctx, task) }()
	await(t, started)
	incoming := make(chan error, 1)
	go func() { incoming <- e.svc.HandleIncoming(ctx, e.incoming("boundary?", 2)) }()
	close(release)
	require.NoError(t, await(t, incoming))
	require.NoError(t, await(t, done))
	require.NoError(t, e.svc.Reply(ctx, e.task(t, 2)))
	require.EqualValues(t, 2, e.sender.calls.Load())
	pending, err := e.repo.Pending(ctx, e.tenant, task.ConversationID, 10)
	require.NoError(t, err)
	require.Empty(t, pending)
}

func TestDeliveryTwoWorkerInstancesSendOnce(t *testing.T) {
	e := newDeliveryEnv(t)
	ctx := context.Background()
	require.NoError(t, e.svc.HandleIncoming(ctx, e.incoming("question?", 1)))
	task := e.task(t, 1)
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	done := make(chan error, 2)
	a := deliveryAnswers{answer: func(context.Context, app.AnswerRequest) (app.Answer, error) {
		started <- struct{}{}
		<-release
		return app.Answer{Text: "answer"}, nil
	}}
	for range 2 {
		svc := e.service(t, a, db.NewTxManager(e.pool), postgres.NewRepository(e.pool))
		go func() { done <- svc.Reply(ctx, task) }()
	}
	await(t, started)
	await(t, started)
	close(release)
	require.NoError(t, await(t, done))
	require.NoError(t, await(t, done))
	require.EqualValues(t, 1, e.sender.calls.Load())
}

func TestDeliveryRecoveryWithoutRunnableJob(t *testing.T) {
	e := newDeliveryEnv(t)
	ctx := context.Background()
	require.NoError(t, e.svc.HandleIncoming(ctx, e.incoming("question?", 1)))
	task := e.task(t, 1)
	require.NoError(t, db.NewTxManager(e.pool).Do(ctx, func(c context.Context) error {
		_, err := e.repo.LockConversation(c, e.tenant, task.ConversationID)
		if err != nil {
			return err
		}
		state, err := e.repo.BeginDelivery(c, e.tenant, task.ConversationID, task.MessageID)
		require.Equal(t, domain.DeliveryNew, state)
		return err
	}))
	require.NoError(t, e.svc.RecoverDeliveries(ctx)) // A fresh/in-flight attempt is not swept.
	conv, err := e.repo.GetConversation(ctx, e.tenant, task.ConversationID)
	require.NoError(t, err)
	require.Equal(t, kernel.StatusBot, conv.Status)
	_, err = e.pool.Exec(ctx, "UPDATE reply_delivery_attempts SET started_at=now()-interval '6 minutes' WHERE message_id=$1", task.MessageID)
	require.NoError(t, err)
	_, err = e.pool.Exec(ctx, "DELETE FROM river_job WHERE args->>'tenant_id'=$1", e.tenant.String())
	require.NoError(t, err)
	require.NoError(t, e.svc.RecoverDeliveries(ctx))
	require.Zero(t, e.sender.calls.Load())
	conv, err = e.repo.GetConversation(ctx, e.tenant, task.ConversationID)
	require.NoError(t, err)
	require.Equal(t, kernel.StatusWaitingOperator, conv.Status)
	var reconciled bool
	require.NoError(t, e.pool.QueryRow(ctx, "SELECT reconciled FROM reply_delivery_attempts WHERE message_id=$1", task.MessageID).Scan(&reconciled))
	require.True(t, reconciled)
	require.NoError(t, e.svc.Release(ctx, e.operator(t), conv.ID))
	require.NoError(t, e.svc.RecoverDeliveries(ctx))
	conv, err = e.repo.GetConversation(ctx, e.tenant, task.ConversationID)
	require.NoError(t, err)
	require.Equal(t, kernel.StatusBot, conv.Status, "a reconciled attempt must not escalate twice")
}

func TestDeliveryRecoveryBeforeAttemptWasRecorded(t *testing.T) {
	e := newDeliveryEnv(t)
	ctx := context.Background()
	require.NoError(t, e.svc.HandleIncoming(ctx, e.incoming("question?", 1)))
	task := e.task(t, 1)
	// River may discard a job rescued after its final attempt crashed during
	// generation, before a delivery fence could be recorded.
	_, err := e.pool.Exec(ctx, `UPDATE river_job SET state='discarded',finalized_at=now() WHERE args->>'tenant_id'=$1`, e.tenant.String())
	require.NoError(t, err)
	_, err = e.pool.Exec(ctx, "UPDATE messages SET created_at=now()-interval '6 minutes' WHERE id=$1", task.MessageID)
	require.NoError(t, err)
	require.NoError(t, e.svc.RecoverDeliveries(ctx))
	var jobs int
	require.NoError(t, e.pool.QueryRow(ctx, "SELECT count(*) FROM river_job WHERE args->>'tenant_id'=$1 AND state='available'", e.tenant.String()).Scan(&jobs))
	require.Equal(t, 1, jobs, "a pending question must survive a crash before the send attempt")
	require.NoError(t, e.svc.RecoverDeliveries(ctx))
	require.NoError(t, e.pool.QueryRow(ctx, "SELECT count(*) FROM river_job WHERE args->>'tenant_id'=$1 AND state='available'", e.tenant.String()).Scan(&jobs))
	require.Equal(t, 1, jobs, "a live recovery task must not be queued again")
	require.NoError(t, e.svc.Reply(ctx, task))
	require.EqualValues(t, 1, e.sender.calls.Load())
}

// Used only by the subprocess crash test. No cleanup or transaction defers run.
func TestDeliveryCrashHelper(t *testing.T) {
	mode := os.Getenv("CLOSER_DELIVERY_CRASH")
	if mode == "" {
		t.Skip("crash subprocess only")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, os.Getenv("TEST_DATABASE_URL"))
	require.NoError(t, err)
	var task app.ReplyTask
	require.NoError(t, json.Unmarshal([]byte(os.Getenv("CLOSER_DELIVERY_TASK")), &task))
	sender := &deliverySender{send: func(context.Context, string, channel.Presentation) error {
		if mode == "before-send" {
			os.Exit(91)
		}
		require.NoError(t, os.WriteFile(os.Getenv("CLOSER_DELIVERY_RECEIPT"), []byte("Telegram accepted"), 0600))
		if mode == "after-send" {
			os.Exit(91)
		}
		return nil
	}}
	tx := &crashCommitTx{base: db.NewTxManager(pool), crash: mode == "before-commit"}
	svc, err := app.NewService(app.Deps{Repo: postgres.NewRepository(pool), Tx: tx, Events: eventbus.New(slog.Default()), Replies: noReplies{}, Answers: deliveryAnswers{}, Bots: deliveryBots{}, Sender: sender})
	require.NoError(t, err)
	require.NoError(t, svc.Reply(ctx, task))
}

type crashCommitTx struct {
	base  *db.TxManager
	crash bool
}

func (x *crashCommitTx) Do(ctx context.Context, fn func(context.Context) error) error {
	return x.base.Do(ctx, func(c context.Context) error {
		err := fn(c)
		if err == nil && x.crash {
			// recoverDelivery also uses a transaction, before the send. Crash only
			// once there is a completed fence in this transaction.
			// The test sender's receipt tells us whether an actual send happened.
			if _, statErr := os.Stat(os.Getenv("CLOSER_DELIVERY_RECEIPT")); statErr == nil {
				os.Exit(91)
			}
		}
		return err
	})
}

func TestDeliveryWorkerProcessRestart(t *testing.T) {
	for _, mode := range []string{"before-send", "after-send", "before-commit", "after-commit"} {
		t.Run(mode, func(t *testing.T) {
			e := newDeliveryEnv(t)
			ctx := context.Background()
			require.NoError(t, e.svc.HandleIncoming(ctx, e.incoming("question?", 1)))
			task := e.task(t, 1)
			receipt := filepath.Join(t.TempDir(), "receipt")
			raw, err := json.Marshal(task)
			require.NoError(t, err)
			cmd := exec.Command(os.Args[0], "-test.run=^TestDeliveryCrashHelper$", "-test.timeout=45s")
			cmd.Env = append(os.Environ(), "CLOSER_DELIVERY_CRASH="+mode, "CLOSER_DELIVERY_TASK="+string(raw), "CLOSER_DELIVERY_RECEIPT="+receipt)
			out, err := cmd.CombinedOutput()
			if mode == "after-commit" {
				require.NoError(t, err, string(out))
			} else {
				var exit *exec.ExitError
				require.ErrorAs(t, err, &exit, string(out))
				require.Equal(t, 91, exit.ExitCode(), string(out))
			}
			state, err := e.repo.Delivery(ctx, e.tenant, task.ConversationID, task.MessageID)
			require.NoError(t, err)
			if mode == "after-commit" {
				require.Equal(t, domain.DeliveryCompleted, state)
			} else {
				require.Equal(t, domain.DeliveryUncertain, state)
			}
			// The new service must recover even if the model is now unavailable.
			restarted := e.service(t, deliveryAnswers{answer: func(context.Context, app.AnswerRequest) (app.Answer, error) {
				return app.Answer{}, errors.New("model down")
			}}, db.NewTxManager(e.pool), postgres.NewRepository(e.pool))
			err = restarted.Reply(ctx, task)
			if mode == "after-commit" {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, app.ErrPermanent)
			}
			require.Zero(t, e.sender.calls.Load(), "restarting must never repeat an uncertain external send")
			conv, err := e.repo.GetConversation(ctx, e.tenant, task.ConversationID)
			require.NoError(t, err)
			if mode == "after-commit" {
				require.Equal(t, kernel.StatusBot, conv.Status)
			} else {
				require.Equal(t, kernel.StatusWaitingOperator, conv.Status)
			}
			_, err = os.Stat(receipt)
			if mode == "before-send" {
				require.True(t, os.IsNotExist(err))
			} else {
				require.NoError(t, err)
			}
			pending, err := e.repo.Pending(ctx, e.tenant, conv.ID, 10)
			require.NoError(t, err)
			require.Empty(t, pending)
		})
	}
}

func TestDeliveryTelegramRecoveryAndBounded429(t *testing.T) {
	t.Run("explicit temporary rejection", func(t *testing.T) {
		e := newDeliveryEnv(t)
		ctx := context.Background()
		require.NoError(t, e.svc.HandleIncoming(ctx, e.incoming("question?", 1)))
		task := e.task(t, 1)
		e.sender.send = func(context.Context, string, channel.Presentation) error {
			return &channel.NotSent{Err: errors.New("Telegram ok=false 503")}
		}
		require.Error(t, e.svc.Reply(ctx, task))
		state, err := e.repo.Delivery(ctx, e.tenant, task.ConversationID, task.MessageID)
		require.NoError(t, err)
		require.Empty(t, state)
		e.sender.send = nil
		require.NoError(t, e.svc.Reply(ctx, task))
		require.EqualValues(t, 2, e.sender.calls.Load())
	})
	t.Run("429 budget survives worker reconstruction", func(t *testing.T) {
		e := newDeliveryEnv(t)
		ctx := context.Background()
		require.NoError(t, e.svc.HandleIncoming(ctx, e.incoming("question?", 1)))
		task := e.task(t, 1)
		e.sender.send = func(context.Context, string, channel.Presentation) error {
			return &channel.RateLimit{After: time.Second}
		}
		tx, err := e.pool.Begin(ctx)
		require.NoError(t, err)
		defer tx.Rollback(ctx)
		worker := rivertest.NewWorker(t, riverpgxv5.New(e.pool), nil, &convjobs.ReplyWorker{Service: e.svc})
		result, err := worker.Work(ctx, t, tx, convjobs.ReplyArgs{Grouped: true, TenantID: e.tenant, ConversationID: task.ConversationID, MessageID: task.MessageID}, nil)
		require.NoError(t, err)
		for i := 0; i < 3; i++ {
			require.Equal(t, river.EventKindJobSnoozed, result.EventKind)
			worker = rivertest.NewWorker(t, riverpgxv5.New(e.pool), nil, &convjobs.ReplyWorker{Service: e.service(t, deliveryAnswers{}, db.NewTxManager(e.pool), postgres.NewRepository(e.pool))})
			result, err = worker.WorkJob(ctx, t, tx, result.Job)
			require.NoError(t, err)
		}
		require.Equal(t, river.EventKindJobCancelled, result.EventKind)
		require.Equal(t, rivertype.JobStateCancelled, result.Job.State)
		require.EqualValues(t, 4, e.sender.calls.Load())
		conv, err := e.repo.GetConversation(ctx, e.tenant, task.ConversationID)
		require.NoError(t, err)
		require.Equal(t, kernel.StatusWaitingOperator, conv.Status)
	})
}
