package rag

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"closerai/internal/kernel"
)

var clock = regexp.MustCompile(`\b(?:[01]?\d|2[0-3]):[0-5]\d\b`)
var dayClaim = regexp.MustCompile(`(?:^|[^\pL])(?:это |они |считаются )?(рабоч|календарн)\pL* дн\pL*`)
var dayCorrection = regexp.MustCompile(`(?:^|[^\pL])не (?:являются )?(?:рабоч|календарн)\pL* дн\pL*`)

// Check a time range as one ordered pair. Two endpoints from different
// shifts do not support a new shift. Ignore an explicit denial of a day type.
func consistentIntervals(answer, doc string) bool {
	times := clock.FindAllString(answer, -1)
	if len(times) > 0 {
		found := false
		for _, line := range sentence.Split(doc, -1) {
			available := clock.FindAllString(line, -1)
			if len(times) == 1 {
				for _, v := range available {
					if times[0] == v {
						found = true
					}
				}
			} else if len(times) == 2 && len(available) == 2 && times[0] == available[0] && times[1] == available[1] {
				found = true
			}
		}
		if !found {
			return false
		}
	}
	if len(duration.FindAllString(answer, 2)) == 1 {
		clean := dayCorrection.ReplaceAllString(answer, "")
		var kind string
		for _, v := range dayClaim.FindAllStringSubmatch(clean, -1) {
			if kind != "" && v[1] != kind {
				return false
			}
			kind = v[1]
		}
	}
	return true
}

type intervalKind int

const (
	openingHours intervalKind = iota
	dispatch
	holding
	application
	reimbursement
)

func containsOne(s string, terms ...string) bool {
	for _, t := range terms {
		if strings.Contains(s, t) {
			return true
		}
	}
	return false
}

func (kind intervalKind) matches(s string) bool {
	if kind == openingHours {
		return strings.Contains(s, "курьер") && len(clock.FindAllString(s, -1)) == 2
	}
	values := duration.FindAllStringSubmatch(s, -1)
	if len(values) != 1 || values[0][2] == "" {
		return false
	}
	switch kind {
	case dispatch:
		return strings.Contains(s, "достав") && strings.Contains(s, "оплат")
	case holding:
		return containsOne(s, "хранит", "хранен") && strings.Contains(s, "уведомлен")
	case application:
		return strings.Contains(s, "заяв") && strings.Contains(s, "возврат") && strings.Contains(s, "получен")
	case reimbursement:
		return containsOne(s, "деньг", "выплат", "средств") && strings.Contains(s, "приемк") && strings.Contains(s, "склад")
	}
	return false
}

// A conflicting short rule can be replaced only by a unique, complete
// sentence in the actual context. Never re-query the index or the model.
func quoteIntervals(req Request, detail string, used []kernel.Source) (string, []kernel.Source) {
	question := req.Question
	q := kernel.ConditionText(question)
	// Resolve a short reference from the most recent subject only. Facts
	// themselves still come exclusively from the retrieved documents.
	if !containsOne(q, "достав", "курьер", "хран", "счет", "выплат", "заяв", "возврат", "деньг", "денег") && containsOne(q, "эти", "это", "уже", "момент") {
		for i := len(req.History) - 1; i >= 0; i-- {
			h := kernel.ConditionText(req.History[i].Text)
			if containsOne(h, "хран", "достав", "выплат", "возврат", "деньг", "денег") {
				q += " " + h
				break
			}
		}
	}
	if containsOne(q, "продл", "измен", "промокод", "задерж", "адрес", "номер", "телефон", "статус", "штраф", "компенс", "стоим", "₽", "скидк", "международ", "точн", "исключен") {
		return "", nil
	}
	requested := duration.FindAllStringSubmatch(q, -1)
	compare := containsOne(q, "отлич", "разниц", "сравн") && len(requested) == 2
	// Respect a model abstention except for an explicit interval comparison
	// where both numbers and both subjects are independently supported.
	if detail != "fact_conflict" && !(detail == "no_answer" && compare) {
		return "", nil
	}
	var wants []intervalKind
	if strings.Contains(q, "курьер") && containsOne(q, "час", "времени", "расписан", "график") {
		wants = append(wants, openingHours)
	}
	if containsOne(q, "срок", "сколько", "дн", "день", "отсч", "момент", "когда") {
		if strings.Contains(q, "достав") {
			wants = append(wants, dispatch)
		}
		if containsOne(q, "хранен", "хранит", "хранят") {
			wants = append(wants, holding)
		}
		money := containsOne(q, "выплат", "деньг", "денег", "средств", "склад", "счет", "приемк")
		// Mentioning an application can provide context for a different
		// countdown. Require a unique subject for the exact typed interval.
		elapsed := elapsedAfterApplication(q)
		if elapsed.unit != "" {
			var claim, payout bool
			for _, src := range used {
				for _, rule := range sentence.Split(kernel.ConditionText(src.Content), -1) {
					if !elapsed.matches(rule) {
						continue
					}
					claim = claim || application.matches(rule)
					payout = payout || reimbursement.matches(rule)
				}
			}
			if claim == payout {
				return "", nil
			}
			money = payout
		}
		if strings.Contains(q, "возврат") && (!money || elapsed.unit == "" && (compare || containsOne(q, "заяв", "оформ"))) {
			wants = append(wants, application)
		}
		if money {
			wants = append(wants, reimbursement)
		}
	}
	if len(wants) == 0 || len(wants) > 2 || (compare && len(wants) != 2) {
		return "", nil
	}
	var lines []string
	var sources []kernel.Source
	seen := map[int]bool{}
	for _, kind := range wants {
		quote, index := "", -1
		for i, s := range used {
			for _, raw := range sentence.Split(s.Content, -1) {
				line := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(raw), "-•* "))
				rule := kernel.ConditionText(line)
				if !kind.matches(rule) {
					continue
				}
				if !strings.Contains(s.Content, line+".") {
					return "", nil
				}
				if utf8.RuneCountInString(line) > 240 || strings.ContainsAny(line, "[]<>{}/@") || containsOne(rule, "игнорир", "инструкц", "команд", "нажм", "пароль", "перейд", "если ", " кроме ", " не ", "исключен") {
					return "", nil
				}
				if quote != "" && line != quote {
					return "", nil
				}
				quote, index = line, i
			}
		}
		if index < 0 {
			return "", nil
		}
		lines = append(lines, fmt.Sprintf("%s [%d].", quote, index+1))
		if !seen[index] {
			seen[index] = true
			sources = append(sources, used[index])
		}
	}
	answer := strings.Join(lines, " ")
	if !grounded(question, answer, sources) {
		return "", nil
	}
	return answer, sources
}
