package jobs

import (
	"context"
	"time"

	"github.com/riverqueue/river"

	"closerai/internal/conversation/app"
	"closerai/internal/platform/jobs"
)

type closeArgs struct{}

func (closeArgs) Kind() string { return "close_inactive_conversations" }

type closeWorker struct {
	river.WorkerDefaults[closeArgs]
	service *app.Service
	after   time.Duration
}

func (w *closeWorker) Work(ctx context.Context, _ *river.Job[closeArgs]) error {
	return w.service.CloseInactive(ctx, w.after)
}

func RegisterAutoClose(queue *jobs.Queue, service *app.Service, after time.Duration) {
	jobs.Register(queue, &closeWorker{service: service, after: after})
	queue.AddPeriodic(river.NewPeriodicJob(river.PeriodicInterval(min(time.Minute, after)), func() (river.JobArgs, *river.InsertOpts) {
		return closeArgs{}, nil
	}, &river.PeriodicJobOpts{RunOnStart: true}))
}
