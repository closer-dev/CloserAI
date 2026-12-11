package kernel

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	staffWord   = `(?:оператор\pL*|человек\pL*|специалист\pL*|менеджер\pL*|сотрудник\pL*)`
	handoffVerb = `(?:позвать|позовите|позови|зовите|зови|подключите|подключи|переключите|переключи|соедините|соедини|свяжите|хочу\s+поговорить|можно|нужен|нужна помощь|дайте|пусть)`
	qualifier   = `(?:пожалуйста|мне|меня|с|со|на|к|из|службы|поддержки|жив\pL*|ваш\pL*|реальн\pL*|техническ\pL*|старш\pL*|главн\pL*|дежурн\pL*|ответит|позвать|поговорить|позовите|связаться)`
)

var (
	quotedText     = regexp.MustCompile(`«[^»]*»|“[^”]*”|"[^"]*"|„[^“]*“`)
	bareOperator   = regexp.MustCompile(`(?i)^(?:оператор|человек|специалист|менеджер|сотрудник|operator|human|agent|/operator(?:@[a-z0-9_]+)?)[.!?\s]*$`)
	askOperator    = regexp.MustCompile(`(?i)` + handoffVerb + `(?:[,\s]+` + qualifier + `)*[,\s]+` + staffWord + `|(?:human|live) (?:agent|support)|speak to (?:a )?(?:human|person|agent)`)
	indirectPrefix = regexp.MustCompile(`(?i)(?:^|[^\pL])(?:не(?:\s+(?:надо|нужно|стоит|хочу|хотелось бы|просил[аи]?))?|без|зачем|почему|no|without|don't(?:\s+want(?:\s+to)?)?|do not(?:\s+want(?:\s+to)?)?)\s+(?:a\s+)?$`)
)

// RequestsOperator recognizes an explicit handoff request in customer text.
func RequestsOperator(question string) bool {
	text := strings.TrimSpace(quotedText.ReplaceAllString(question, " "))
	if bareOperator.MatchString(text) {
		return true
	}
	for _, match := range askOperator.FindAllStringIndex(text, -1) {
		before := text[:match[0]]
		if before != "" {
			last, _ := utf8.DecodeLastRuneInString(before)
			if unicode.IsLetter(last) {
				continue
			}
		}
		if !indirectPrefix.MatchString(before) {
			return true
		}
	}
	return false
}
