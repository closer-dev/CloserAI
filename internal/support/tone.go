package support

import (
	"context"
	"regexp"
	"strings"
	"unicode"

	"github.com/google/uuid"
)

type turn struct{ Role, Text string }
type operatorContext struct {
	Tone        string `json:"tone"`
	Urgent      bool   `json:"urgent"`
	Repeated    bool   `json:"repeated"`
	Instruction string `json:"-"`
	History     []turn `json:"-"`
}
type styleKey struct{}

func OperatorContext(ctx context.Context) operatorContext {
	o, _ := ctx.Value(styleKey{}).(operatorContext)
	return o
}

var hostile = regexp.MustCompile(`(?i)(?:хамств|идиот|дебил|урод|туп[ыо]|мошенник|нахал|безобраз|развод|бесит|издева|отвратит|возмутит|черт возьми|бля[дт]|хрен|задолба|ненавиж|fuck|idiot|ridiculous)`)
var worried = regexp.MustCompile(`(?i)(?:не получил|не приш|расстро|волную|пережива|недовол|достало|жалоб|проблем|плохо|ужас|обман|разочар|почему до сих|жду уже|worried|disappointed)`)
var hurry = regexp.MustCompile(`(?i)(?:срочн|немедлен|сегодня же|прямо сейчас|как можно скорее|urgent|asap|срывает)`)
var repeat = regexp.MustCompile(`(?i)(?:сколько раз|повторяю|опять|уже писал|в третий раз|снова|второй раз|again)`)

func analyzeTone(text string, history []turn) operatorContext {
	o := operatorContext{Tone: "Нейтральный", History: history}
	letters, upper := 0, 0
	for _, r := range text {
		if unicode.IsLetter(r) {
			letters++
		}
		if unicode.IsUpper(r) {
			upper++
		}
	}
	client := text
	for _, h := range history {
		if h.Role == "customer" {
			client += " " + h.Text
			if normalizePhrase(h.Text) == normalizePhrase(text) {
				o.Repeated = true
			}
		}
	}
	o.Instruction = "Подготовь черновик от лица сотрудника. Без приветствия, оценок клиента и неподтверждённых обещаний. "
	switch {
	case hostile.MatchString(client):
		o.Tone = "Резкий тон"
		o.Instruction += "Спокойно признай неудобство. Не спорь, не повторяй грубость. Предложи конкретный следующий шаг. "
	case worried.MatchString(client) || strings.Contains(client, "!!!") || letters >= 8 && upper*5 > letters*4:
		o.Tone = "Недовольство"
		o.Instruction += "Прояви эмпатию, признай затруднение и покажи путь к решению. "
	default:
		o.Instruction += "Отвечай доброжелательно и по существу. "
	}
	o.Urgent = hurry.MatchString(client)
	o.Repeated = o.Repeated || repeat.MatchString(client)
	if o.Urgent {
		o.Instruction += "Сначала укажи самое быстрое доступное действие. "
	}
	if o.Repeated {
		o.Instruction += "Учти повторное обращение. Не запрашивай повторно известные сведения. "
	}
	return o
}

func (s *Service) assistContext(ctx context.Context, id uuid.UUID, last int64, question string) (operatorContext, string, error) {
	var names []string
	err := s.pool.QueryRow(ctx, `SELECT ARRAY[coalesce(u.first_name,''),coalesce(u.last_name,''),coalesce(u.username,'')] FROM conversations c JOIN customers u ON u.id=c.customer_id WHERE c.id=$1`, id).Scan(&names)
	if err != nil {
		return operatorContext{}, "", err
	}
	rows, err := s.pool.Query(ctx, `SELECT sender,left(text,400) FROM messages WHERE conversation_id=$1 AND id<$2 AND sender IN ('customer','operator','bot') AND left(text,1)<>'/' ORDER BY id DESC LIMIT 3`, id, last)
	if err != nil {
		return operatorContext{}, "", err
	}
	defer rows.Close()
	var history []turn
	for rows.Next() {
		var h turn
		if err := rows.Scan(&h.Role, &h.Text); err != nil {
			return operatorContext{}, "", err
		}
		h.Text = mask(h.Text, names)
		history = append([]turn{h}, history...)
	}
	return analyzeTone(question, history), mask(question, names), rows.Err()
}
