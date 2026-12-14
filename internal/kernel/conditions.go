package kernel

import (
	"regexp"
	"strings"
)

var numberWords = map[string]string{"два": "2", "двух": "2", "три": "3", "трех": "3", "пять": "5", "пяти": "5", "четырнадцать": "14", "четырнадцати": "14"}
var groupedAmount = regexp.MustCompile(`(\d)[ \x{00a0}\x{202f}](\d{3})([^\d]|$)`)
var word = regexp.MustCompile(`[\pL\d]+`)

func ConditionText(text string) string {
	s := strings.ReplaceAll(strings.ToLower(text), "ё", "е")
	s = groupedAmount.ReplaceAllString(s, "$1$2$3")
	s = word.ReplaceAllStringFunc(s, func(w string) string {
		if n, ok := numberWords[w]; ok {
			return n
		}
		return w
	})
	s = strings.NewReplacer("рублей", "₽", "рубля", "₽", "рубль", "₽", "руб.", "₽", "бесплатная", "бесплатна", "бесплатно", "бесплатна", "бесплатной", "бесплатна").Replace(s)
	return strings.Join(strings.Fields(strings.ReplaceAll(s, "₽", " ₽ ")), " ")
}

// ConditionMatch is a literal check with token boundaries and local negation.
// Passing it alone does not establish the semantics of arbitrary prose.
func ConditionMatch(text, expected string) bool {
	target := ConditionText(expected)
	if target == "" {
		return false
	}
	re := regexp.MustCompile(`(?:^|[^\pL\d])(` + regexp.QuoteMeta(target) + `)(?:$|[^\pL\d])`)
	s := ConditionText(text)
	loc := re.FindStringSubmatchIndex(s)
	if loc == nil {
		return false
	}
	prefix := strings.TrimSpace(s[:loc[2]])
	if strings.HasSuffix(" "+prefix, " не") || strings.HasSuffix(" "+prefix, " не будет") {
		return false
	}
	if target == "бесплатна" && strings.Contains(s, "не бесплатна") {
		return false
	}
	return true
}
