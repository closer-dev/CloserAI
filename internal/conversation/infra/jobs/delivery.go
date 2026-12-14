package jobs

import (
	"context"
	"time"

	"closerai/internal/conversation/app"
	"closerai/internal/platform/jobs"
	"github.com/riverqueue/river"
)

type recoverDeliveryArgs struct{}

func (recoverDeliveryArgs) Kind() string { return "conversation.recover_delivery" }

type recoverDeliveryWorker struct {
	river.WorkerDefaults[recoverDeliveryArgs]
	service *app.Service
}

func (w *recoverDeliveryWorker) Work(ctx context.Context, _ *river.Job[recoverDeliveryArgs]) error {
	return w.service.RecoverDeliveries(ctx)
}

func RegisterDeliveryRecovery(queue *jobs.Queue, service *app.Service) {
	jobs.Register(queue, &recoverDeliveryWorker{service: service})
	queue.AddPeriodic(river.NewPeriodicJob(river.PeriodicInterval(time.Minute), func() (river.JobArgs, *river.InsertOpts) {
		return recoverDeliveryArgs{}, &river.InsertOpts{UniqueOpts: river.UniqueOpts{ByArgs: true}}
	}, &river.PeriodicJobOpts{RunOnStart: true}))
}
