package tgapi

import (
	"html"
	"strings"

	"closerai/internal/kernel/channel"
)

func formatHTML(text string, styles []channel.TextStyle) (string, bool) {
	if len(styles) == 0 {
		return "", false
	}
	sections := strings.Split(text, "\n\n")
	if len(styles) != len(sections) {
		return "", false
	}
	for i, section := range sections {
		safe := html.EscapeString(section)
		switch styles[i] {
		case channel.TextHeading:
			safe = "<b>" + safe + "</b>"
		case channel.TextQuote:
			safe = "<blockquote>" + safe + "</blockquote>"
		case channel.TextCode:
			safe = "<code>" + safe + "</code>"
		}
		sections[i] = safe
	}
	return strings.Join(sections, "\n\n"), true
}
