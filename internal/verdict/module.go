package verdict

import (
	"context"
	"time"

	"closerai/internal/kernel"
	"closerai/internal/platform/eventbus"
	"closerai/internal/platform/jobs"
	"github.com/riverqueue/river"
)

type generateArgs struct{ Task }

func (generateArgs) Kind() string { return "verdict.generate" }

type generateWorker struct {
	river.WorkerDefaults[generateArgs]
	service *Service
}

func (w *generateWorker) Work(ctx context.Context, j *river.Job[generateArgs]) error {
	return w.service.Process(ctx, j.Args.Task)
}

type recoverArgs struct{}

func (recoverArgs) Kind() string { return "verdict.recover" }

type recoverWorker struct {
	river.WorkerDefaults[recoverArgs]
	service *Service
	queue   *jobs.Queue
}

func (w *recoverWorker) Work(ctx context.Context, _ *river.Job[recoverArgs]) error {
	tasks, err := w.service.Discover(ctx)
	if err != nil {
		return err
	}
	for _, t := range tasks {
		if err := enqueue(ctx, w.queue, t); err != nil {
			return err
		}
	}
	return nil
}
func enqueue(ctx context.Context, q *jobs.Queue, t Task) error {
	return q.Enqueue(ctx, generateArgs{t}, &river.InsertOpts{MaxAttempts: 3, UniqueOpts: river.UniqueOpts{ByArgs: true, ByPeriod: time.Minute}})
}
func Register(s *Service, q *jobs.Queue, bus *eventbus.Bus) {
	jobs.Register(q, &generateWorker{service: s})
	jobs.Register(q, &recoverWorker{service: s, queue: q})
	q.AddPeriodic(river.NewPeriodicJob(river.PeriodicInterval(time.Minute), func() (river.JobArgs, *river.InsertOpts) { return recoverArgs{}, nil }, &river.PeriodicJobOpts{RunOnStart: true}))
	eventbus.Subscribe(bus, func(ctx context.Context, e kernel.ConversationClosed) error {
		return enqueue(ctx, q, Task{e.TenantID, e.ConversationID})
	})
}
