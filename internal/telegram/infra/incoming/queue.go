// Package incoming persists webhook deliveries before acknowledging Telegram.
package incoming

import (
	"context"

	"github.com/riverqueue/river"

	"closerai/internal/platform/jobs"
	"closerai/internal/telegram/app"
	"closerai/internal/telegram/domain"
)

type args struct {
	domain.Inbound
}

func (args) Kind() string { return "telegram.incoming" }

type worker struct {
	river.WorkerDefaults[args]
	inbox app.Inbox
}

func (w *worker) Work(ctx context.Context, job *river.Job[args]) error {
	return w.inbox.Deliver(ctx, job.Args.Inbound)
}

type scheduler struct{ queue *jobs.Queue }

func (s scheduler) Deliver(ctx context.Context, message domain.Inbound) error {
	queue := river.QueueDefault
	if action, _ := message.Message.PrivateAction(); !message.Group && action == "" {
		queue = jobs.InboxQueue
	}
	return s.queue.Enqueue(ctx, args{Inbound: message}, &river.InsertOpts{Queue: queue,
		MaxAttempts: 6, UniqueOpts: river.UniqueOpts{ByArgs: true},
	})
}

func Register(queue *jobs.Queue, inbox app.Inbox) app.Inbox {
	jobs.Register(queue, &worker{inbox: inbox})
	return scheduler{queue: queue}
}
