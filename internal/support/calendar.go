package support

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"closerai/internal/kernel"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type calendar struct {
	ID    uuid.UUID `json:"id"`
	Code  string    `json:"code"`
	Title string    `json:"title"`
	Zone  string    `json:"zone"`
}

func (s *Service) calendars(ctx context.Context, bot uuid.UUID) ([]calendar, error) {
	rows, err := s.q(ctx).Query(ctx, "SELECT id,code,title,zone FROM support_calendars WHERE bot_id=$1 ORDER BY code", bot)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[calendar])
}
func (s *Service) refreshCalendars(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT calendar_id FROM support_waiters WHERE active`)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	var result error
	for _, id := range ids {
		err = s.tx.Do(ctx, func(ctx context.Context) error {
			if err := calendarLock(ctx, s.q(ctx), id); err != nil {
				return err
			}
			return s.matchSlots(ctx, id)
		})
		result = errors.Join(result, err)
	}
	return result
}

// Caller locks the calendar first. The partial unique indexes also protect a
// customer and a slot against competing holds and bookings.
func (s *Service) matchSlots(ctx context.Context, id uuid.UUID) error {
	q := s.q(ctx)
	_, err := q.Exec(ctx, `UPDATE support_offers o SET state='expired' FROM support_slots t
	WHERE t.calendar_id=$1 AND t.id=o.slot_id AND o.state='offered' AND o.expires_at<=now()`, id)
	if err != nil {
		return err
	}
	for i := 0; i < 100; i++ {
		var offer, bot uuid.UUID
		var chat int64
		var label, title, zone string
		err := q.QueryRow(ctx, `WITH candidate AS (
		 SELECT t.id slot,w.id waiter,t.starts_at
		 FROM support_slots t JOIN support_calendars cal ON cal.id=t.calendar_id
		 JOIN support_waiters w ON w.calendar_id=t.calendar_id AND w.active
		 WHERE t.calendar_id=$1 AND t.available AND t.starts_at>now()
		 AND (extract(hour from t.starts_at AT TIME ZONE cal.zone)*60+extract(minute from t.starts_at AT TIME ZONE cal.zone))>=w.after_minute
		 AND NOT EXISTS(SELECT FROM support_offers o WHERE (o.slot_id=t.id OR o.waiter_id=w.id) AND o.state IN ('offered','booked'))
		 AND NOT EXISTS(SELECT FROM support_offers o WHERE o.slot_id=t.id AND o.waiter_id=w.id)
		 ORDER BY w.opened_at,w.id,t.starts_at LIMIT 1
		), offer AS (
		 INSERT INTO support_offers(slot_id,waiter_id,expires_at,state)
		 SELECT slot,waiter,least(starts_at,now()+interval '15 minutes'),'offered' FROM candidate RETURNING *
		)
		SELECT o.id,cal.bot_id,cu.tg_user_id,cal.title,cal.zone,to_char(t.starts_at AT TIME ZONE cal.zone,'DD.MM.YYYY HH24:MI')
		FROM offer o JOIN support_slots t ON t.id=o.slot_id JOIN support_calendars cal ON cal.id=t.calendar_id
		JOIN support_waiters w ON w.id=o.waiter_id JOIN customers cu ON cu.id=w.customer_id`, id).Scan(&offer, &bot, &chat, &title, &zone, &label)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		body := fmt.Sprintf("Освободилось окно · %s\n%s (%s). Предложение действует 15 минут или до начала записи.", title, label, zone)
		if err := s.notify(ctx, bot, chat, "offer", offer.String(), body, [][]string{{"/book " + offer.String(), "/decline " + offer.String()}}); err != nil {
			return err
		}
	}
	return nil
}
func (s *Service) waitCommand(ctx context.Context, c kernel.SupportChat, cmd string, args []string) (kernel.SupportReply, error) {
	if cmd == "/book" || cmd == "/decline" || cmd == "/unbook" {
		return s.offerAction(ctx, c, cmd, args)
	}
	cals, err := s.calendars(ctx, c.BotID)
	if err != nil {
		return kernel.SupportReply{}, err
	}
	if len(cals) == 0 {
		return say("Расписание пока не опубликовано. Чтобы уточнить время, напишите /operator."), nil
	}
	if len(args) == 0 {
		return s.waitOverview(ctx, c, cals)
	}
	var cal calendar
	for _, item := range cals {
		if item.Code == args[0] {
			cal = item
			break
		}
	}
	if cal.ID == uuid.Nil {
		return say("Выберите расписание из /wait."), nil
	}
	if cmd == "/wait" && len(args) == 1 {
		return say("С какого времени вам удобно? Укажите местное время для "+cal.Title+" ("+cal.Zone+"). Например: /wait "+cal.Code+" 18:30", []string{"/wait " + cal.Code + " 00:00", "/wait " + cal.Code + " 18:00"}), nil
	}
	if err := calendarLock(ctx, s.q(ctx), cal.ID); err != nil {
		return kernel.SupportReply{}, err
	}
	if cmd == "/unwait" {
		_, err := s.q(ctx).Exec(ctx, `WITH removed AS(UPDATE support_waiters SET active=false WHERE calendar_id=$1 AND customer_id=$2 AND active RETURNING id)
		UPDATE support_offers SET state='declined' WHERE waiter_id IN(SELECT id FROM removed) AND state='offered'`, cal.ID, c.CustomerID)
		if err != nil {
			return kernel.SupportReply{}, err
		}
		return say("Ожидание отменено."), s.matchSlots(ctx, cal.ID)
	}
	if len(args) != 2 {
		return say("Укажите время в формате ЧЧ:ММ."), nil
	}
	t, err := time.Parse("15:04", args[1])
	if err != nil {
		return say("Укажите время в формате ЧЧ:ММ."), nil
	}
	minute := t.Hour()*60 + t.Minute()
	// Changing a preference also releases an old hold. An identical command
	// preserves FIFO position and any offer already received.
	_, err = s.q(ctx).Exec(ctx, `WITH removed AS(UPDATE support_waiters SET active=false WHERE calendar_id=$1 AND customer_id=$2 AND active AND after_minute<>$3 RETURNING id)
		UPDATE support_offers SET state='declined' WHERE waiter_id IN(SELECT id FROM removed) AND state='offered'`, cal.ID, c.CustomerID, minute)
	if err != nil {
		return kernel.SupportReply{}, err
	}
	_, err = s.q(ctx).Exec(ctx, `INSERT INTO support_waiters(calendar_id,customer_id,after_minute) VALUES($1,$2,$3) ON CONFLICT(calendar_id,customer_id) WHERE active DO NOTHING`, cal.ID, c.CustomerID, minute)
	if err != nil {
		return kernel.SupportReply{}, err
	}
	return say(fmt.Sprintf("Вы в листе ожидания «%s» с %s (%s). Когда появится подходящее окно, я пришлю предложение.", cal.Title, args[1], cal.Zone)), s.matchSlots(ctx, cal.ID)
}
func (s *Service) waitOverview(ctx context.Context, c kernel.SupportChat, cals []calendar) (kernel.SupportReply, error) {
	var buttons [][]string
	lines := []string{"Расписание и лист ожидания"}
	for _, cal := range cals {
		lines = append(lines, cal.Code+" · "+cal.Title+" ("+cal.Zone+")")
		buttons = append(buttons, []string{"/wait " + cal.Code})
	}
	rows, err := s.q(ctx).Query(ctx, `SELECT cal.code,w.after_minute,COALESCE(o.state,''),COALESCE(o.id::text,''),
	COALESCE(to_char(t.starts_at AT TIME ZONE cal.zone,'DD.MM HH24:MI'),'')
	FROM support_waiters w JOIN support_calendars cal ON cal.id=w.calendar_id
	LEFT JOIN support_offers o ON o.waiter_id=w.id AND (o.state='booked' OR (o.state='offered' AND o.expires_at>now()))
	LEFT JOIN support_slots t ON t.id=o.slot_id WHERE cal.bot_id=$1 AND w.customer_id=$2 AND
	(w.active OR (o.state='booked' AND t.starts_at>now())) ORDER BY w.opened_at`, c.BotID, c.CustomerID)
	if err != nil {
		return kernel.SupportReply{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var code, state, id, label string
		var minute int
		if err := rows.Scan(&code, &minute, &state, &id, &label); err != nil {
			return kernel.SupportReply{}, err
		}
		switch state {
		case "booked":
			lines = append(lines, "Запись: "+code+" · "+label)
			buttons = append(buttons, []string{"/unbook " + id})
		case "offered":
			lines = append(lines, "Предложение: "+code+" · "+label)
			buttons = append(buttons, []string{"/book " + id, "/decline " + id})
		default:
			lines = append(lines, fmt.Sprintf("Ожидание: %s с %02d:%02d", code, minute/60, minute%60))
			buttons = append(buttons, []string{"/unwait " + code})
		}
	}
	return say(strings.Join(lines, "\n"), buttons...), rows.Err()
}
func (s *Service) offerAction(ctx context.Context, c kernel.SupportChat, cmd string, args []string) (kernel.SupportReply, error) {
	if len(args) != 1 {
		return say("Откройте /wait и выберите своё предложение."), nil
	}
	id, err := uuid.Parse(args[0])
	if err != nil {
		return say("Откройте /wait и выберите своё предложение."), nil
	}
	q := s.q(ctx)
	var cal uuid.UUID
	err = q.QueryRow(ctx, `SELECT cal.id FROM support_offers o JOIN support_waiters w ON w.id=o.waiter_id
	JOIN support_calendars cal ON cal.id=w.calendar_id WHERE cal.bot_id=$1 AND w.customer_id=$2 AND o.id=$3 FOR UPDATE OF cal`, c.BotID, c.CustomerID, id).Scan(&cal)
	if errors.Is(err, pgx.ErrNoRows) {
		return say("Предложение не найдено."), nil
	}
	if err != nil {
		return kernel.SupportReply{}, err
	}
	var state, label string
	var valid bool
	var waiter uuid.UUID
	err = q.QueryRow(ctx, `SELECT o.state,o.expires_at>now() AND t.starts_at>now() AND t.available,o.waiter_id,
	to_char(t.starts_at AT TIME ZONE cal.zone,'DD.MM.YYYY HH24:MI')||' ('||cal.zone||')' FROM support_offers o JOIN support_slots t ON t.id=o.slot_id JOIN support_calendars cal ON cal.id=t.calendar_id WHERE o.id=$1`, id).Scan(&state, &valid, &waiter, &label)
	if err != nil {
		return kernel.SupportReply{}, err
	}
	switch {
	case cmd == "/book" && state == "booked":
		return say("Запись подтверждена: " + label), nil
	case cmd == "/unbook" && state == "booked":
		_, err = q.Exec(ctx, "UPDATE support_offers SET state='cancelled' WHERE id=$1", id)
	case cmd == "/decline" && state == "offered":
		_, err = q.Exec(ctx, "UPDATE support_offers SET state='declined' WHERE id=$1", id)
	case cmd == "/book" && state == "offered" && valid:
		_, err = q.Exec(ctx, `WITH booked AS(UPDATE support_offers SET state='booked' WHERE id=$1 RETURNING waiter_id) UPDATE support_waiters SET active=false WHERE id IN(SELECT waiter_id FROM booked)`, id)
		return say("Запись подтверждена: " + label), err
	default:
		return say("Предложение больше недоступно. Проверьте /wait."), nil
	}
	if err != nil {
		return kernel.SupportReply{}, err
	}
	return say("Отменено. Текущие записи и ожидание доступны в /wait."), s.matchSlots(ctx, cal)
}

var waitIntent = regexp.MustCompile(`(?i)(?:лист ожидания|хочу записаться|нужна запись|запишите меня|жду свободное окно)`)
var numericAfter = regexp.MustCompile(`(?i)(?:после|с)\s+([0-9]{1,2})(?::([0-9]{2}))?(?:\s*(вечера|утра))?(?:\s|[,.!?]|$)`)

func (s *Service) naturalWait(ctx context.Context, c kernel.SupportChat, text string) (kernel.SupportReply, error) {
	if !waitIntent.MatchString(text) {
		return kernel.SupportReply{}, nil
	}
	lower := strings.ToLower(text)
	at := ""
	switch {
	case strings.Contains(lower, "после шести вечера") || strings.Contains(lower, "с шести вечера"):
		at = "18:00"
	default:
		if m := numericAfter.FindStringSubmatch(text); m != nil {
			h, _ := strconv.Atoi(m[1])
			mins, _ := strconv.Atoi(m[2])
			if strings.EqualFold(m[3], "вечера") && h < 12 {
				h += 12
			}
			if h >= 0 && h < 24 && mins >= 0 && mins < 60 {
				at = fmt.Sprintf("%02d:%02d", h, mins)
			}
		}
	}
	if at == "" {
		return s.waitCommand(ctx, c, "/wait", nil)
	}
	cals, err := s.calendars(ctx, c.BotID)
	if err != nil {
		return kernel.SupportReply{}, err
	}
	if len(cals) == 1 {
		return s.waitCommand(ctx, c, "/wait", []string{cals[0].Code, at})
	}
	if len(cals) == 0 {
		return s.waitCommand(ctx, c, "/wait", nil)
	}
	var rows [][]string
	var names []string
	for _, v := range cals {
		names = append(names, v.Code+" · "+v.Title+" ("+v.Zone+")")
		rows = append(rows, []string{"/wait " + v.Code + " " + at})
	}
	return say("Выберите услугу. Учитываю пожелание с "+at+" по местному времени:\n"+strings.Join(names, "\n"), rows...), nil
}
