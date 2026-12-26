// Package support implements the business workflows behind the private Telegram chat.
package support

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"closerai/internal/kernel"
	"closerai/internal/kernel/channel"
	"closerai/internal/platform/db"
	"closerai/internal/platform/jobs"
	"closerai/internal/platform/llm"
	"closerai/internal/platform/lookup"
)

type Service struct {
	Ops           Operations
	Tools         lookup.Catalog
	Profile       string
	Vendor, Model string
	Note          func(context.Context, uuid.UUID, uuid.UUID, string) error
	UploadPolicy  func(context.Context, uuid.UUID, string, string, []byte) (uuid.UUID, error)
	PolicyAnswer  func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, string) (PolicyAnswer, error)
	PublishFAQ    func(context.Context, uuid.UUID, string, string) (uuid.UUID, error)
	pool          *pgxpool.Pool
	tx            *db.TxManager
	queue         *jobs.Queue
	sender        channel.Sender
	model         llm.Provider
}

func New(pool *pgxpool.Pool, queue *jobs.Queue, sender channel.Sender, model llm.Provider) *Service {
	s := &Service{pool: pool, tx: db.NewTxManager(pool), queue: queue, sender: sender, model: model}
	jobs.Register(queue, &translationWorker{s: s})
	jobs.Register(queue, &planWorker{s: s})
	jobs.Register(queue, &policyWorker{s: s})
	jobs.Register(queue, &gapWorker{s: s})
	jobs.Register(queue, &noticeWorker{s: s})
	jobs.Register(queue, &tickWorker{s: s})
	queue.AddPeriodic(river.NewPeriodicJob(river.PeriodicInterval(time.Minute), func() (river.JobArgs, *river.InsertOpts) { return tick{}, nil }, &river.PeriodicJobOpts{RunOnStart: true}))
	return s
}
func (s *Service) q(ctx context.Context) db.DBTX { return db.Executor(ctx, s.pool) }
func say(text string, buttons ...[]string) kernel.SupportReply {
	return kernel.SupportReply{Text: text, Buttons: buttons}
}
func (s *Service) Command(text string) bool {
	f := strings.Fields(text)
	if len(f) == 0 {
		return false
	}
	cmd, _, _ := strings.Cut(strings.ToLower(f[0]), "@")
	switch cmd {
	case "/lookup", "/helped", "/need_staff", "/claim_invalid", "/staff_linked", "/orders", "/order", "/wait", "/book", "/decline", "/unbook", "/unwait", "/incidents", "/watch", "/unwatch", "/language", "/branch":
		return true
	}
	return false
}
func (s *Service) Handle(ctx context.Context, c kernel.SupportChat, text string) (kernel.SupportReply, error) {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return kernel.SupportReply{}, nil
	}
	cmd, _, _ := strings.Cut(strings.ToLower(fields[0]), "@")
	switch cmd {
	case "/helped", "/need_staff":
		return s.feedback(ctx, c, cmd, fields[1:])
	case "/language":
		return s.language(ctx, c, fields[1:])
	case "/voice_ok", "/voice_edit", "/voice_cancel":
		return say("Нет голосового сообщения для подтверждения."), nil
	case "/orders", "/order":
		return s.orders(ctx, c, strings.Join(fields[1:], " "))
	case "/staff_linked":
		return say("Напоминания об очереди подключены."), nil
	case "/claim_invalid":
		return say("Ссылка недействительна или уже использована."), nil
	case "/wait", "/book", "/decline", "/unwait", "/unbook":
		return s.waitCommand(ctx, c, cmd, fields[1:])
	}
	// Explicit bookings and subscriptions remain accessible during an operator handoff.
	if cmd == "/watch" || cmd == "/unwatch" || cmd == "/incidents" {
		return s.incident(ctx, c, text, cmd, fields[1:])
	}
	if c.Status != kernel.StatusBot {
		return kernel.SupportReply{}, nil
	}
	if !strings.HasPrefix(cmd, "/") && !kernel.RequestsOperator(text) {
		r, err := s.flow(ctx, c.BotID, text)
		if err != nil {
			return kernel.SupportReply{}, err
		}
		switch r.Action {
		case "booking":
			return s.waitCommand(ctx, c, "/wait", nil)
		case "diagnosis":
			return s.diagnostic(ctx, c, text, "/diagnose", nil)
		case "order":
			return s.orders(ctx, c, "")
		case "staff":
			return kernel.SupportReply{Text: "Подключаю специалиста.", Handoff: true}, nil
		case "reply":
			return say(r.Answer), nil
		}
	}
	if cmd == "/lookup" || !strings.HasPrefix(cmd, "/") {
		if r, err := s.prepareLookup(ctx, c, text); err != nil || r.Text != "" {
			return r, err
		}
	}
	if !strings.HasPrefix(cmd, "/") || cmd == "/branch" {
		r, err := s.branch(ctx, c, text, cmd, fields[1:])
		if r.Text != "" || err != nil {
			return r, err
		}
	}
	if !strings.HasPrefix(cmd, "/") {
		r, err := s.incident(ctx, c, text, cmd, fields[1:])
		if r.Text != "" || err != nil {
			return r, err
		}
	}
	r, err := s.diagnostic(ctx, c, text, cmd, fields[1:])
	if r.Text != "" || err != nil {
		return r, err
	}
	if r, err := s.naturalWait(ctx, c, text); err != nil || r.Text != "" {
		return r, err
	}
	if answer, err := s.learned(ctx, c.BotID, text); err != nil || answer != "" {
		return say(answer), err
	}
	if orderQuestion.MatchString(text) {
		ref := ""
		if m := orderReference.FindStringSubmatch(text); m != nil {
			ref = m[1]
		}
		return s.orders(ctx, c, ref)
	}
	return kernel.SupportReply{}, nil
}

type notice struct {
	ID uuid.UUID `json:"id"`
}

func (notice) Kind() string { return "support.notify" }

type noticeWorker struct {
	river.WorkerDefaults[notice]
	s *Service
}

func (w *noticeWorker) Work(ctx context.Context, job *river.Job[notice]) error {
	s := w.s
	return s.tx.Do(ctx, func(ctx context.Context) error {
		var bot uuid.UUID
		var chat int64
		var topic, key, body string
		var encoded []byte
		err := s.q(ctx).QueryRow(ctx, `SELECT bot_id,chat_id,topic,event_key,body,buttons FROM support_notices
		WHERE id=$1 AND delivered_at IS NULL FOR UPDATE`, job.Args.ID).Scan(&bot, &chat, &topic, &key, &body, &encoded)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		valid, err := s.noticeRelevant(ctx, bot, chat, topic, key)
		if err != nil {
			return err
		}
		if valid {
			var buttons [][]string
			if err := json.Unmarshal(encoded, &buttons); err != nil {
				return err
			}
			_, err = s.sender.Send(ctx, bot, chat, body, channel.SupportButtons(buttons))
			if err != nil {
				return err
			}
		}
		_, err = s.q(ctx).Exec(ctx, "UPDATE support_notices SET delivered_at=now() WHERE id=$1", job.Args.ID)
		return err
	})
}
func (s *Service) noticeRelevant(ctx context.Context, bot uuid.UUID, chat int64, topic, key string) (bool, error) {
	if topic == "automation" {
		var ok bool
		err := s.q(ctx).QueryRow(ctx, `SELECT EXISTS(SELECT FROM support_staff st JOIN users u ON st.user_id=u.id JOIN support_automation a ON a.bot_id=st.bot_id WHERE a.bot_id=$1 AND st.chat_id=$2 AND a.alerts AND u.role='owner' AND u.is_active)`, bot, chat).Scan(&ok)
		return ok, err
	}
	if topic == "task" {
		var ok bool
		err := s.q(ctx).QueryRow(ctx, `SELECT EXISTS(SELECT FROM support_followups f JOIN conversations c ON c.id=f.conversation_id JOIN support_staff st ON st.bot_id=c.bot_id AND st.user_id=f.assignee JOIN users u ON u.id=f.assignee WHERE f.id=$1 AND f.done_at IS NULL AND u.is_active AND c.bot_id=$2 AND st.chat_id=$3)`, key, bot, chat).Scan(&ok)
		return ok, err
	}
	if topic == "reminder" || topic == "gap_digest" {
		var subscribed bool
		err := s.q(ctx).QueryRow(ctx, "SELECT EXISTS(SELECT FROM support_staff s JOIN users u ON u.id=s.user_id WHERE bot_id=$1 AND chat_id=$2 AND u.is_active AND ($3='reminder' OR u.role='owner'))", bot, chat, topic).Scan(&subscribed)
		if !subscribed || err != nil {
			return false, err
		}
		if topic == "reminder" {
			return s.reminderActive(ctx, key)
		}
	}
	if topic == "incident" {
		var ok bool
		err := s.q(ctx).QueryRow(ctx, "SELECT EXISTS(SELECT FROM support_subscribers s JOIN customers cu ON cu.id=s.customer_id JOIN support_incidents i ON i.id=s.incident_id WHERE i.bot_id=$1 AND cu.tg_user_id=$2 AND i.id=$3)", bot, chat, key).Scan(&ok)
		return ok, err
	}
	if topic != "offer" {
		return true, nil
	}
	var active bool
	err := s.q(ctx).QueryRow(ctx, "SELECT EXISTS(SELECT FROM support_offers WHERE id=$1 AND state='offered' AND expires_at>now())", key).Scan(&active)
	return active, err
}
func (s *Service) notify(ctx context.Context, bot uuid.UUID, chat int64, topic, key, body string, buttons [][]string) error {
	data, err := json.Marshal(buttons)
	if err != nil {
		return err
	}
	var id uuid.UUID
	err = s.q(ctx).QueryRow(ctx, `INSERT INTO support_notices(bot_id,chat_id,topic,event_key,body,buttons)
	VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING RETURNING id`, bot, chat, topic, key, body, data).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.queue.Enqueue(ctx, notice{id}, nil)
}

type tick struct{}

func (tick) Kind() string { return "support.tick" }

type tickWorker struct {
	river.WorkerDefaults[tick]
	s *Service
}

func (w *tickWorker) Work(ctx context.Context, _ *river.Job[tick]) error {
	_, err := w.s.pool.Exec(ctx, "DELETE FROM support_speech_cache WHERE updated_at<now()-interval '1 day'")
	expired := w.s.expireVisitors(ctx, nil)
	return errors.Join(err, expired, w.s.refreshCalendars(ctx), w.s.remind(ctx), w.s.remindTasks(ctx), w.s.digest(ctx), w.s.automate(ctx))
}

func calendarLock(ctx context.Context, q db.DBTX, id uuid.UUID) error {
	var locked uuid.UUID
	return q.QueryRow(ctx, "SELECT id FROM support_calendars WHERE id=$1 FOR UPDATE", id).Scan(&locked)
}
