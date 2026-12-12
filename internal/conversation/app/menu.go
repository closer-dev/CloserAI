package app

import (
	"fmt"
	"strings"

	"closerai/internal/conversation/domain"
	"closerai/internal/kernel"
	"closerai/internal/kernel/channel"
)

const (
	deliveryButton = "🚚 Доставка"
	returnsButton  = "↩️ Возврат"
	pickupButton   = "📦 Самовывоз"
)

func (s *Service) expandQuestion(text string) string {
	if !s.demoFAQ {
		return text
	}
	for _, example := range demoExamples {
		if example.button == text {
			return example.question
		}
	}
	return text
}

func (s *Service) canReply(conv domain.Conversation, message domain.Message) bool {
	if conv.Status == kernel.StatusClosed {
		return false
	}
	if conv.BotReplies() {
		return true
	}
	switch message.Command() {
	case domain.StartCommand, "/menu", "/help", "/faq", "/status", "/operator", "/cancel":
		return true
	default:
		return false
	}
}

func (s *Service) keyboard(status kernel.ConversationStatus, faq bool) channel.Presentation {
	var rows [][]string
	switch status {
	case kernel.StatusWaitingOperator:
		rows = [][]string{{domain.ButtonStatus, domain.ButtonCancel}, {domain.ButtonMenu, channel.FilesButton}}
	case kernel.StatusOperator:
		rows = [][]string{{domain.ButtonStatus, domain.ButtonMenu}, {channel.FilesButton}}
	default:
		rows = [][]string{{domain.ButtonFAQ, domain.ButtonStatus}, {channel.FilesButton, domain.ButtonOperator}, {channel.ShareButton, channel.TestFilesButton}, {returnButton}}
		if faq && s.demoFAQ {
			rows = [][]string{
				{demoExamples[0].button, demoExamples[1].button},
				{demoExamples[2].button, demoExamples[3].button},
				{demoExamples[4].button, channel.TestFilesButton},
				{domain.ButtonMenu, domain.ButtonOperator},
			}
		}
	}
	return channel.Presentation{
		Keyboard: rows, BoldHeading: true,
		Styles: map[string]channel.ButtonStyle{
			channel.FilesButton: channel.Success, channel.ShareButton: channel.Primary,
			channel.TestFilesButton: channel.Success,
			domain.ButtonCancel:     channel.Danger, domain.ButtonFAQ: channel.Primary,
		},
	}
}

type commandReply struct {
	text       string
	sections   []channel.TextStyle
	nextStatus kernel.ConversationStatus
	statusNote string
	showTopics bool
}

func courtesy(text string) string {
	switch strings.ToLower(strings.Trim(strings.TrimSpace(text), " .,!?:)👋🙏")) {
	case "привет", "здравствуйте", "добрый день", "добрый вечер", "доброе утро":
		return "hello"
	case "спасибо", "большое спасибо", "спасибо большое", "благодарю":
		return "thanks"
	}
	return ""
}

func (s *Service) commandResponse(conv domain.Conversation, command, greeting string) commandReply {
	status := statusMessage(conv)
	switch command {
	case "hello":
		return commandReply{text: "Здравствуйте! Чем могу помочь?"}
	case "thanks":
		return commandReply{text: "Пожалуйста! Если появится ещё вопрос, пишите сюда."}
	case domain.StartCommand, "/menu":
		if !conv.BotReplies() {
			return commandReply{text: status}
		}
		if command == domain.StartCommand && strings.TrimSpace(greeting) != "" {
			return commandReply{text: domain.Greeting(greeting)}
		}
		return welcomeGuide()
	case "/help":
		return helpGuide()
	case "/faq":
		if !conv.BotReplies() {
			return commandReply{text: status}
		}
		if !s.demoFAQ {
			return helpGuide()
		}
		return examplesGuide()
	case "/status":
		return commandReply{text: status}
	case "/operator":
		if !conv.BotReplies() {
			return commandReply{text: status}
		}
		return commandReply{
			text:       "👤 Подключаю специалиста.\n\n" + reference(conv) + "\nОпишите здесь детали, которые ему пригодятся.",
			nextStatus: kernel.StatusWaitingOperator,
			statusNote: "Клиент попросил подключить специалиста.",
		}
	case "/cancel":
		switch conv.Status {
		case kernel.StatusWaitingOperator:
			return commandReply{
				text:       "✓ Вызов отменён\n\nСнова могу помочь с вопросом. Напишите его или выберите тему в меню.",
				nextStatus: kernel.StatusBot,
				statusNote: "Клиент отменил ожидание специалиста.",
			}
		case kernel.StatusOperator:
			return commandReply{text: "👤 Специалист уже ведёт обращение\n\nЕсли вопрос решён, сообщите ему в этом чате."}
		default:
			return commandReply{text: "💬 Активного вызова специалиста нет.\n\nЕсли нужен человек, выберите «Специалист»."}
		}
	default:
		return commandReply{text: "💬 Доступные действия\n\nОткройте /menu или напишите вопрос обычным текстом."}
	}
}

func reference(conv domain.Conversation) string {
	return "Обращение #" + strings.ToUpper(conv.ID.String()[:8])
}

func statusMessage(conv domain.Conversation) string {
	var title, detail string
	switch conv.Status {
	case kernel.StatusWaitingOperator:
		title = "🕒 Ожидаем специалиста"
		detail = "Можно дописать детали здесь или отменить вызов."
	case kernel.StatusOperator:
		title = "👤 Специалист ведёт диалог"
		detail = "Пишите в этот чат. Специалист увидит ваши сообщения."
	default:
		title = "🟢 Бот на связи"
		detail = "Можно задать вопрос или позвать специалиста."
	}
	return fmt.Sprintf("%s\n\n%s\n%s", title, reference(conv), detail)
}
