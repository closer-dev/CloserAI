package support

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// General facts are reconstructed from a closed grammar. No raw customer or
// employee text, names, order references or model-generated guesses enter FAQ.
type factType struct {
	title            string
	question, answer *regexp.Regexp
}

func fact(title, question, answer string) factType {
	wrap := func(s string) *regexp.Regexp { return regexp.MustCompile("^(?:" + s + ")$") }
	return factType{title, wrap(question), wrap(answer)}
}

var facts = map[string]factType{
	"hours": fact("Когда открыт магазин?",
		`(?:какие (?:у вас )?)?(?:часы|режим|график|время) работы(?: (?:магазина|у вас|вашего магазина))?|когда (?:ваш )?магазин (?:будет )?открыт|когда (?:будет )?открыт (?:ваш )?магазин|(?:когда|во сколько|со скольки|до скольки) (?:вы |магазин )?(?:открываетесь|закрываетесь|работаете|открывается|закрывается|работает)(?: магазин)?|как (?:вы работаете|работает (?:ваш )?магазин)`,
		`(?:(?:наш )?(?:магазин |мы )?(?:работаем|работает|открыты|открыт|часы работы|график работы)[: ]*|магазин )?(?:(ежедневно|каждый день|по будням) )?(?:с )?([01]?\d|2[0-3])(?::([0-5]\d))? *(?:до|-) *([01]?\d|2[0-3])(?::([0-5]\d))?(?: (ежедневно|каждый день|без выходных|по будням))?`),
	"delivery": fact("Сколько стоит доставка?", `(?:сколько стоит|какая стоимость|какая цена|сколько будет стоить|цена|стоимость) (?:у вас )?доставк[аи](?: у вас)?|доставка сколько стоит`,
		`(?:(?:стоимость )?доставк[аи] *(?:стоит|составляет|[-:])? *)?([1-9]\d{0,3}) *(?:рублей|рубля|рубль|руб|₽)`),
	"free": fact("От какой суммы доставка бесплатная?", `(?:от какой суммы(?: заказа)?|когда) (?:доставка бесплатна[я]?|бесплатная доставка)|бесплатная доставка от какой суммы`,
		`(?:(?:бесплатная доставка|доставка бесплатна[я]?) )?от ([1-9]\d{0,4}) *(?:рублей|рубля|рубль|руб|₽)`),
	"returns": fact("В какой срок можно вернуть товар?", `(?:в какой срок|в течение скольких дней|за сколько дней) можно вернуть товар|(?:какой )?срок возврата(?: товара)?`,
		`(?:(?:товар можно вернуть|вернуть товар можно|возврат возможен|срок возврата(?: товара)?)(?: -)? )?(?:в течение )?([1-9]\d?) (календарных |рабочих )?(дней|дня|день)( с (?:момента|даты) (?:покупки|получения))?`),
	"pickup": fact("Доступен ли самовывоз?", `(?:есть|доступен|возможен) (?:ли )?(?:у вас )?самовывоз|можно ли забрать (?:товар|заказ) самостоятельно`,
		`(?:да )?самовывоз (доступен|есть|возможен|недоступен|невозможен)|(?:да )?(есть|доступен|возможен) самовывоз|самовывоза (нет)`),
	"card": fact("Можно ли оплатить картой?", `можно (?:ли )?(?:у вас )?(?:оплатить|расплатиться) (?:банковской )?картой|(?:вы )?принимаете (?:ли вы )?карты`,
		`(?:да )?(?:можно оплатить картой|принимаем карты|оплата картой (?:доступна|возможна)|картой можно)`),
}

func plain(text string) string {
	text = strings.ToLower(strings.TrimSpace(text))
	text = strings.NewReplacer("—", "-", "–", "-", "ё", "е", ",", " ").Replace(text)
	text = strings.Join(strings.Fields(strings.Trim(text, "?!. ")), " ")
	for _, start := range []string{"здравствуйте ", "добрый день ", "привет ", "подскажите пожалуйста ", "подскажите "} {
		text = strings.TrimPrefix(text, start)
	}
	return strings.TrimSuffix(text, " пожалуйста")
}
func faqTopic(question string) string {
	text := plain(question)
	for k, f := range facts {
		if f.question.MatchString(text) {
			return k
		}
	}
	return ""
}
func faqAnswer(topic, answer string) string {
	f, ok := facts[topic]
	if !ok {
		return ""
	}
	m := f.answer.FindStringSubmatch(plain(answer))
	if m == nil {
		return ""
	}
	switch topic {
	case "hours":
		if m[1] != "" && m[6] != "" {
			return ""
		}
		days := map[string]string{"ежедневно": "Ежедневно ", "каждый день": "Ежедневно ", "без выходных": "Ежедневно ", "по будням": "По будням "}[m[1]+m[6]]
		clock := func(h, v string) string {
			hour, _ := strconv.Atoi(h)
			minute, _ := strconv.Atoi(v)
			return fmt.Sprintf("%02d:%02d", hour, minute)
		}
		a, b := clock(m[2], m[3]), clock(m[4], m[5])
		if a >= b {
			return ""
		}
		return days + "с " + a + " до " + b + "."
	case "delivery":
		return "Стоимость доставки — " + m[1] + " ₽."
	case "free":
		return "Бесплатная доставка от " + m[1] + " ₽."
	case "returns":
		return "Срок возврата — " + m[1] + " " + m[2] + m[3] + m[4] + "."
	case "pickup":
		if m[1] == "недоступен" || m[1] == "невозможен" || m[3] == "нет" {
			return "Самовывоз недоступен."
		}
		return "Самовывоз доступен."
	case "card":
		return "Оплата картой доступна."
	}
	return ""
}

func (s *Service) learn(ctx context.Context, b uuid.UUID) error {
	return s.tx.Do(ctx, func(ctx context.Context) error {
		q := s.q(ctx)
		var since, until time.Time
		// A small overlap catches concurrent transactions. Replaying a vote never adds weight.
		err := q.QueryRow(ctx, `SELECT greatest(since,coalesce(learned_at-interval '5 minutes',since),now()-interval '30 days'),now() FROM support_automation WHERE bot_id=$1 AND learning FOR UPDATE`, b).Scan(&since, &until)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		rows, err := q.Query(ctx, `SELECT c.customer_id,question.text,m.text,m.created_at FROM messages m
 JOIN conversations c ON m.conversation_id=c.id AND c.bot_id=$1 JOIN customers u ON u.id=c.customer_id AND u.tg_user_id>0
 JOIN users staff ON m.user_id=staff.id AND staff.tenant_id=c.tenant_id
 JOIN LATERAL (SELECT text FROM messages prev WHERE prev.conversation_id=c.id AND prev.sender='customer' AND prev.id<m.id AND left(prev.text,1)<>'/' AND closer_lower(trim(prev.text)) NOT IN ('оператор','позвать оператора','связаться с оператором') ORDER BY prev.id DESC LIMIT 1) question ON true
 WHERE m.sender='operator' AND m.created_at>=$2 AND m.created_at<=$3 AND length(m.text)<=256 AND length(question.text)<=160
 AND NOT EXISTS(SELECT FROM support_branch_choice bc WHERE bc.conversation_id=c.id)
 ORDER BY m.created_at,m.id`, b, since, until)
		if err != nil {
			return err
		}
		type vote struct {
			Customer         uuid.UUID
			Question, Answer string
			At               time.Time
		}
		votes, err := pgx.CollectRows(rows, pgx.RowToStructByPos[vote])
		if err != nil {
			return err
		}
		if _, err = q.Exec(ctx, "DELETE FROM support_votes WHERE bot_id=$1 AND answered_at<now()-interval '30 days'", b); err != nil {
			return err
		}
		for _, v := range votes {
			topic := faqTopic(v.Question)
			if topic == "" {
				continue
			}
			answer := faqAnswer(topic, v.Answer)
			if answer == "" {
				continue
			}
			_, err = q.Exec(ctx, `INSERT INTO support_votes(bot_id,topic,customer_id,answer,answered_at) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(bot_id,topic,customer_id) DO UPDATE SET answer=excluded.answer,answered_at=excluded.answered_at WHERE excluded.answered_at>=support_votes.answered_at`, b, topic, v.Customer, answer, v.At)
			if err != nil {
				return err
			}
		}
		if _, err = q.Exec(ctx, "UPDATE support_automation SET learned_at=$2 WHERE bot_id=$1", b, until); err != nil {
			return err
		}
		if len(votes) == 0 {
			return nil
		}
		for topic, spec := range facts {
			var n, variants int
			var answer string
			err = q.QueryRow(ctx, `SELECT count(*),count(DISTINCT answer),coalesce(min(answer),'') FROM support_votes WHERE bot_id=$1 AND topic=$2`, b, topic).Scan(&n, &variants, &answer)
			if err != nil {
				return err
			}
			if n == 0 {
				continue
			}
			r, err := q.Exec(ctx, `UPDATE support_faq SET state='conflict',removed_at=now() WHERE bot_id=$1 AND topic=$2 AND state='active' AND (answer<>$3 OR $4::int>1)`, b, topic, answer, variants)
			if err != nil {
				return err
			}
			if r.RowsAffected() > 0 {
				if err = s.signal(ctx, b, "learning", "Ответы расходятся. Приостановлено правило «"+spec.title+"»"); err != nil {
					return err
				}
			}
			if n < 5 || variants != 1 {
				continue
			}
			r, err = q.Exec(ctx, `INSERT INTO support_faq(bot_id,topic,question,answer,votes,state) VALUES($1,$2,$3,$4,$5,'active') ON CONFLICT DO NOTHING`, b, topic, spec.title, answer, n)
			if err != nil {
				return err
			}
			if r.RowsAffected() > 0 {
				if err = s.signal(ctx, b, "learning", fmt.Sprintf("База знаний · %d клиентов. Добавлен ответ на вопрос «%s» %s Отменить можно в разделе «Самообучение».", n, spec.title, answer)); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func (s *Service) learned(ctx context.Context, b uuid.UUID, text string) (string, error) {
	topic := faqTopic(text)
	if topic == "" {
		return "", nil
	}
	var answer string
	err := s.q(ctx).QueryRow(ctx, "SELECT answer FROM support_faq WHERE bot_id=$1 AND topic=$2 AND state='active'", b, topic).Scan(&answer)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return answer, err
}
