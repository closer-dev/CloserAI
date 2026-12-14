package rag

import (
	"regexp"
	"strconv"
	"strings"

	"closerai/internal/kernel"
)

var duration = regexp.MustCompile(`(\d+) (?:(календарн|рабоч)\pL* )?(?:дн\pL*|день)(?:[^\pL]|$)`)
var impliedPrice = regexp.MustCompile(`(?:^| )(?:за|на) (\d{3,7})[?!.]*$`)
var price = regexp.MustCompile(`(от |свыше |более )?(\d+) ₽`)
var sentence = regexp.MustCompile(`[.!?;\n]+`)
var contactNumber = regexp.MustCompile(`(?:^|[^0-9])(?:\+?[0-9][() -]*){7,15}(?:[^0-9]|$)`)
var startEvents = []string{"получен", "приемк", "оплат", "уведомлен"}

type dayInterval struct {
	number string
	unit   string
}

func (d dayInterval) matches(s string) bool {
	for _, span := range duration.FindAllStringSubmatch(s, -1) {
		if span[1] == d.number && span[2] == d.unit {
			return true
		}
	}
	return false
}

func elapsedAfterApplication(q string) dayInterval {
	if strings.Contains(q, "заяв") && containsOne(q, "пошл", "идут", "отсч", "начал", "прошл", "момент", "считат") {
		if d := duration.FindAllStringSubmatch(q, 2); len(d) == 1 && d[0][2] != "" {
			return dayInterval{d[0][1], d[0][2]}
		}
	}
	return dayInterval{}
}

func grounded(question, text string, cited []kernel.Source) bool {
	var source string
	for _, s := range cited {
		source += s.Content + "\n"
	}
	q := kernel.ConditionText(question)
	if containsOne(q, "курьер", "достав") && !containsOne(q, "заказ №", "номер", "артикул") {
		if m := impliedPrice.FindStringSubmatch(q); len(m) > 0 {
			q += " " + m[1] + " ₽"
		}
	}
	a := kernel.ConditionText(citation.ReplaceAllString(text, ""))
	doc := kernel.ConditionText(source)
	if !consistentIntervals(a, doc) {
		return false
	}
	// Silence about an extra service does not make it free, forbidden or
	// available. A base delivery tariff cannot establish a surcharge.
	if containsOne(q, "доплат", "надбавк") && !containsOne(doc, "доплат", "надбавк") {
		return false
	}
	if containsOne(q, "номер телефона", "телефон", "позвонить") && !contactNumber.MatchString(doc) {
		return false
	}
	if strings.Contains(q, "продл") && !strings.Contains(doc, "продл") {
		return false
	}
	if tracking.MatchString(q) && (!tracking.MatchString(doc) || strings.Contains(a, "сразу") && !strings.Contains(a, "не сразу") && !strings.Contains(doc, "сразу")) {
		return false
	}
	if strings.Contains(a, "деньги уже") || strings.Contains(a, "мы вернули деньги") {
		return false
	}
	// Only compare durations that have a unit in the source. A short answer
	// about one interval need not repeat other numbers from the same page.
	asked := duration.FindAllStringSubmatch(q, -1)
	reported := make(map[string]bool)
	for _, line := range sentence.Split(a, -1) {
		for _, m := range duration.FindAllStringSubmatch(line, -1) {
			matched := false
			for _, rule := range sentence.Split(doc, -1) {
				for _, r := range duration.FindAllStringSubmatch(rule, -1) {
					if r[1] != m[1] || r[2] != m[2] {
						continue
					}
					valid := true
					for _, event := range startEvents {
						if r[2] != "" && strings.Contains(rule, event) && !strings.Contains(line, event) {
							valid = false
						}
					}
					if strings.Contains(rule, "исходный способ оплаты") && !strings.Contains(line, "исходн") {
						valid = false
					}
					if strings.Contains(rule, "склад") && (!strings.Contains(line, "склад") || strings.Contains(line, "получен")) {
						valid = false
					}
					if strings.Contains(rule, "получен") && strings.Contains(line, "приемк") {
						valid = false
					}
					if valid {
						matched = true
					}
				}
			}
			reported[m[1]] = true
			if !matched {
				return false
			}
		}
	}
	if elapsed := elapsedAfterApplication(q); elapsed.unit != "" && !elapsed.matches(a) {
		return false
	}
	// An answer comparing intervals must cover each requested interval.
	if len(asked) > 1 {
		for _, d := range asked {
			if !reported[d[1]] {
				return false
			}
		}
	}
	if !deliveryConsistent(q, a, doc) {
		return false
	}
	for _, m := range price.FindAllStringSubmatch(a, -1) {
		if m[1] != "" {
			if !kernel.ConditionMatch(doc, m[0]) {
				return false
			}
		} else if !kernel.ConditionMatch(doc, m[0]) && !kernel.ConditionMatch(q, m[0]) {
			return false
		}
	}
	return true
}

// Only decide a single explicit courier tariff, not combinations of fees,
// pickup, discounts or several orders.
func deliveryConsistent(q, a, doc string) bool {
	if !(strings.Contains(q, "достав") || strings.Contains(q, "курьер")) || strings.Contains(q, "самовывоз") {
		return true
	}
	amounts := price.FindAllStringSubmatch(q, -1)
	if len(amounts) != 1 {
		return true
	}
	var fee, threshold string
	strict := false
	for _, line := range sentence.Split(doc, -1) {
		if !strings.Contains(line, "достав") || strings.Contains(line, "самовывоз") {
			continue
		}
		for _, v := range price.FindAllStringSubmatch(line, -1) {
			if v[1] != "" && strings.Contains(line, "бесплатн") {
				if threshold != "" && threshold != v[2] {
					return false
				}
				threshold = v[2]
				strict = v[1] != "от "
			} else if v[1] == "" && strings.Contains(line, "стоимост") {
				fee = v[2]
			}
		}
	}
	if threshold == "" || fee == "" {
		return true
	}
	n, _ := strconv.Atoi(amounts[0][2])
	limit, _ := strconv.Atoi(threshold)
	free := n > limit || n == limit && !strict
	if strings.Contains(a, "самовывоз") {
		var courier []string
		for _, line := range sentence.Split(a, -1) {
			if !strings.Contains(line, "самовывоз") {
				courier = append(courier, line)
			}
		}
		a = strings.Join(courier, ". ")
	}
	if free {
		return kernel.ConditionMatch(a, "бесплатна") && !kernel.ConditionMatch(a, fee+" ₽")
	}
	return kernel.ConditionMatch(a, fee+" ₽") && !kernel.ConditionMatch(a, "бесплатна")
}

func acknowledgesMissingFact(answer string) bool {
	a := normalize(answer)
	return containsOne(a, "нет информации", "нет сведений", "не указано в источнике", "не указан в источнике", "информация отсутствует", "нет данных") ||
		(containsOne(a, "источник", "документ", "материал") && containsOne(a, "не указан", "не приведен", "не описан"))
}
