// Package conversation — ограниченный контекст «Диалоги»: клиенты бота,
// диалоги и сообщения, статусы bot / waiting_operator / operator / closed,
// ответы бота клиенту.
//
// Слои: domain (модель и порты) → app (сценарии) → infra (БД, задачи river).
// Этот файл — composition root контекста. Ответ бота (AnswerProvider),
// отправка в Telegram (Sender) и настройки бота (BotProfile) приходят
// из main.go адаптерами к другим контекстам.
package conversation

import (
	"closerai/internal/conversation/api"
	"closerai/internal/kernel/channel"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"time"

	"closerai/internal/conversation/app"
	convjobs "closerai/internal/conversation/infra/jobs"
	"closerai/internal/conversation/infra/postgres"
	"closerai/internal/platform/jobs"
)

type Deps struct {
	Support    app.Support
	Pool       *pgxpool.Pool
	Tx         app.TxManager
	Events     app.Events
	Jobs       *jobs.Queue
	Answers    app.AnswerProvider
	Bots       app.BotProfile
	Sender     channel.Sender
	CloseAfter time.Duration
	DemoFAQ    bool
}

type Module struct {
	// Service — публичный API контекста; HandleIncoming вызывает telegram.
	Service *app.Service
}

func New(d Deps) (*Module, error) {
	svc, err := app.NewService(app.Deps{
		Support: d.Support, Repo: postgres.NewRepository(d.Pool),
		Tx:      d.Tx,
		Events:  d.Events,
		Replies: convjobs.ReplyScheduler{Queue: d.Jobs},
		Answers: d.Answers,
		Bots:    d.Bots,
		Sender:  d.Sender,
		DemoFAQ: d.DemoFAQ,
	})
	if err != nil {
		return nil, err
	}
	jobs.Register(d.Jobs, &convjobs.ReplyWorker{Service: svc})
	convjobs.RegisterDeliveryRecovery(d.Jobs, svc)
	if d.CloseAfter > 0 {
		convjobs.RegisterAutoClose(d.Jobs, svc, d.CloseAfter)
	}
	return &Module{Service: svc}, nil
}

func (m *Module) Routes(r gin.IRouter) { api.Routes(r, m.Service) }
