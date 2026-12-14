package rag

import (
	"regexp"
	"strconv"
	"strings"

	"closerai/internal/kernel"
)

var duration = regexp.MustCompile(`(\d+) (?:(календарн|рабоч)\pL* )?(?:дн\pL*|день)(?:[^\pL]|$)`)
var price = regexp.MustCompile(`(от |свыше |более )?(\d+) ₽`)
var sentence = regexp.MustCompile(`[.!?;\n]+`)
var startEvents = []string{"получен", "приемк", "оплат", "уведомлен"}

func grounded(question, text string, cited []kernel.Source) bool {
	var source string
	for _, s := range cited {
		source += s.Content + "\n"
	}
	q := kernel.ConditionText(question)
	a := kernel.ConditionText(citation.ReplaceAllString(text, ""))
	doc := kernel.ConditionText(source)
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
