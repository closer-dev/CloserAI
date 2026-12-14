package channel

import (
	"github.com/google/uuid"
	"strings"
)

var actionLabels = map[string]string{"/helped": "Помогло", "/need_staff": "Нужен человек", "/book": "Забронировать", "/decline": "Пропустить окно", "/unbook": "Отменить запись", "/watch": "Сообщить, когда исправят", "/unwatch": "Отписаться"}

func SupportCallback(data string) (command, label string, ok bool) {
	cmd, ok := strings.CutPrefix(data, "cw:")
	if !ok || len(data) > 64 {
		return "", "", false
	}
	head, arg, ok := strings.Cut(cmd, " ")
	label = actionLabels[head]
	if !ok || label == "" {
		return "", "", false
	}
	if _, err := uuid.Parse(arg); err != nil {
		return "", "", false
	}
	return cmd, label, true
}

// Telegram can show a human-readable inline button while retaining the full,
// scoped offer ID in the callback. Other controls use the reply keyboard.
func SupportButtons(rows [][]string) Presentation {
	var actions [][]Action
	for _, row := range rows {
		var buttons []Action
		for _, cmd := range row {
			data := "cw:" + cmd
			_, label, ok := SupportCallback(data)
			if !ok {
				return Presentation{Keyboard: rows}
			}
			buttons = append(buttons, Action{Label: label, Callback: data})
		}
		actions = append(actions, buttons)
	}
	return Presentation{Actions: actions}
}
