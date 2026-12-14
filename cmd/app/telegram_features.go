package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	botapp "closerai/internal/bot/app"
	"closerai/internal/kernel"
	"closerai/internal/kernel/channel"
	"closerai/internal/knowledge"
	knowledgedomain "closerai/internal/knowledge/domain"
	"closerai/internal/platform/limits"
	"closerai/internal/platform/llm"
	"closerai/internal/rag"
	ragdomain "closerai/internal/rag/domain"
	"closerai/internal/support"
	tgapp "closerai/internal/telegram/app"
	tgdomain "closerai/internal/telegram/domain"
	"closerai/testdata/manual"
)

type telegramFeatures struct {
	support   *support.Service
	speech    support.Transcriber
	journal   llm.Journal
	knowledge *knowledge.Service
	rag       rag.Service
	bots      *botapp.Service
	telegram  *tgapp.Service
}

var _ tgapp.InlineSearch = (*telegramFeatures)(nil)

func (f *telegramFeatures) Articles(ctx context.Context, tenant, bot uuid.UUID, question string) ([]tgdomain.InlineArticle, error) {
	snippets, err := f.knowledge.PublishedSnippets(ctx, tenant, bot, rag.LexicalQuery(question))
	if err != nil {
		return nil, err
	}
	results := make([]tgdomain.InlineArticle, 0, len(snippets))
	for _, snippet := range snippets {
		if snippet.Excerpt == "" {
			continue
		}
		title := shorten(snippet.Title, 90)
		results = append(results, tgdomain.InlineArticle{
			ID: strconv.FormatInt(snippet.ID, 10), Title: "📚 " + title,
			Description: shorten(snippet.Excerpt, 140),
			Text:        "💬 CloserAI · По базе знаний\n\n" + shorten(snippet.Excerpt, 1400) + "\n\nИсточник: " + title,
		})
	}
	return results, nil
}

func (f *telegramFeatures) group(ctx context.Context, msg tgdomain.Inbound) error {
	text := "💬 CloserAI · Вопрос в группе\n\nНапишите /ask@" + msg.BotUsername + " и вопрос. Дальше можно ответить на моё сообщение."
	if msg.Message.Text != "" {
		bot, err := f.bots.Get(ctx, msg.TenantID, msg.BotID)
		if err != nil {
			return err
		}
		request := rag.Request{
			TenantID: msg.TenantID, Scope: kernel.KnowledgeScope{PublishedOnly: true, Audience: msg.BotID},
			Threshold: float64(bot.Settings.HandoffThreshold), Question: shorten(msg.Message.Text, 1500),
		}
		if msg.Message.ReplyText != "" {
			request.History = []rag.Turn{{Role: "assistant", Text: msg.Message.ReplyText}}
		}
		answerCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
		answer, err := f.rag.Answer(llm.WithOperation(answerCtx, msg.TenantID, msg.BotID, llm.Group, []int64{msg.Message.ChatID, msg.Message.ID}), request)
		cancel()
		var limited *limits.Exceeded
		switch {
		case errors.As(err, &limited):
			text = "Лимит ответов исчерпан. Попробуйте позже."
		case err == nil && !answer.Handoff:
			text = "💬 CloserAI · Ответ\n\n" + shorten(answer.Text, 2700) + answerSources(answer.Sources)
		case errors.Is(err, context.DeadlineExceeded) || answer.Reason == "model_unavailable":
			articles, searchErr := f.Articles(ctx, msg.TenantID, msg.BotID, msg.Message.Text)
			if searchErr != nil {
				return searchErr
			}
			if len(articles) > 0 {
				text = articles[0].Text
			} else {
				text = "⏳ Ответ задерживается\n\nПопробуйте чуть позже или задайте вопрос в личном чате."
			}
		case answer.Reason == "operator_requested":
			text = "👤 Нужен специалист?\n\nОткройте личный чат с CloserAI и вызовите его командой /operator."
		case err == nil || errors.Is(err, ragdomain.ErrInvalidQuestion):
			text = "🔎 В опубликованных материалах ответа не нашлось\n\nПопробуйте уточнить вопрос. Для личного документа откройте чат с ботом."
		default:
			return err
		}
	}
	style := channel.Presentation{
		BoldHeading: true, ReplyTo: msg.Message.ID, ThreadID: msg.Message.ThreadID,
	}
	if link := botLink(msg.BotUsername); link != "" {
		style.Actions = [][]channel.Action{{{Label: "💬 Открыть личный чат", Style: channel.Primary, URL: link}}}
	}
	return f.send(ctx, msg, text, style)
}

func (f *telegramFeatures) personal(ctx context.Context, msg tgdomain.Inbound, action, argument string) error {
	m := msg.Message
	if m.ChatType != tgdomain.ChatPrivate || m.From == nil || m.From.ID != m.ChatID || m.From.ID <= 0 {
		return nil
	}
	owner := knowledge.TelegramOwner{TenantID: msg.TenantID, BotID: msg.BotID, UserID: m.From.ID}
	var text string
	var err error
	style := channel.Presentation{BoldHeading: true, ReplyTo: m.ID}
	switch action {
	case "testfiles":
		return f.testFiles(ctx, msg)
	case "upload":
		text, err = f.upload(ctx, owner, m)
	case "files":
		text, err = f.files(ctx, owner)
	case "forget":
		text, err = f.forget(ctx, owner, argument)
	case "doc":
		text, err = f.askDocument(llm.WithOperation(ctx, msg.TenantID, msg.BotID, llm.Personal, []int64{m.ChatID, m.ID}), owner, argument)
	case "share":
		text = "↗️ CloserAI в других чатах\n\n• Быстрый ответ — введите @" + msg.BotUsername + " и вопрос, затем выберите карточку.\n• В группе — добавьте бота и отправьте /ask@" + msg.BotUsername + " с вопросом.\n• Можно также отправить сообщение с упоминанием бота, чтобы он ответил гостем."
		if link := botLink(msg.BotUsername); link != "" {
			emptyQuery := ""
			style.Actions = [][]channel.Action{
				{{Label: "🔎 Вызвать в другом чате", Style: channel.Primary, InlineQuery: &emptyQuery}},
				{{Label: "➕ Добавить в группу", Style: channel.Success, URL: link + "?startgroup=closerai"}},
			}
		}
	default:
		text = fileHelp
	}
	if err != nil {
		return err
	}
	return f.send(ctx, msg, text, style)
}

func (f *telegramFeatures) testFiles(ctx context.Context, msg tgdomain.Inbound) error {
	files := []tgdomain.OutgoingFile{
		{Name: "CloserAI-delivery.txt", Content: manual.Delivery},
		{Name: "CloserAI-returns.md", Content: manual.Returns},
		{Name: "CloserAI-guide.html", Content: manual.Guide},
	}
	const caption = "<b>🧪 Набор для проверки CloserAI</b>\n\n" +
		"Пришлите <b>TXT</b> и <b>MD</b> обратно в этот чат как файлы. Когда они будут готовы в /files, задайте вопрос через /doc.\n\n" +
		"В <b>HTML-памятке</b> есть готовые вопросы и ожидаемые ответы. Откройте её в браузере."
	err := f.telegram.SendDocuments(ctx, msg.BotID, msg.Message.ChatID, msg.Message.ID, files, caption)
	if errors.Is(err, tgdomain.ErrChatUnavailable) || errors.Is(err, tgdomain.ErrBotUnavailable) {
		return nil
	}
	return err
}

const fileHelp = "📂 Личные документы\n\n1. Пришлите PDF, TXT, MD или DOCX как файл. Максимум 10 МБ на файл.\n2. Я разделю текст на фрагменты. Статус и число фрагментов видны в /files.\n3. Спросите через /doc, например «/doc Что сказано о сроках?». Можно ответить на сообщение о приёме файла.\n\nФайлы доступны в этом личном чате. Чтобы удалить файл и его фрагменты, используйте /forget с кодом из /files."

func (f *telegramFeatures) upload(ctx context.Context, owner knowledge.TelegramOwner, message tgdomain.Message) (string, error) {
	name, err := knowledge.TelegramFilename(message.Document.Name, message.Document.Size)
	if err != nil {
		return "📎 Не получилось принять файл\n\n" + err.Error() + ".", nil
	}
	data, err := f.telegram.Download(ctx, owner.BotID, message.Document.ID, knowledge.MaxTelegramFileBytes)
	switch {
	case errors.Is(err, tgdomain.ErrFileTooLarge):
		return "📎 Файл больше 10 МБ\n\nРазделите документ и пришлите части отдельно.", nil
	case errors.Is(err, tgdomain.ErrFileUnavailable):
		return "📎 Файл недоступен\n\nПрикрепите документ заново как файл.", nil
	case err != nil:
		return "", err
	}
	doc, err := f.knowledge.UploadTelegram(ctx, owner, message.ID, name, data)
	if errors.Is(err, knowledge.ErrTelegramQuota) {
		return "📂 Достигнут лимит хранения\n\nНа человека — до 10 документов и 30 МБ. Удалите ненужные через /forget или уточните доступное место у владельца бота.", nil
	}
	if err != nil {
		return "", err
	}
	return tgdomain.FileReceivedHeading + "\n\n" + doc.Title + "\nСтатус: " + fileStatus(doc.Status) +
		".\n\nПроверьте /files, затем задайте вопрос через /doc или ответьте на это сообщение.", nil
}

func (f *telegramFeatures) files(ctx context.Context, owner knowledge.TelegramOwner) (string, error) {
	docs, err := f.knowledge.ListTelegram(ctx, owner)
	if err != nil {
		return "", err
	}
	if len(docs) == 0 {
		return fileHelp, nil
	}
	var text strings.Builder
	text.WriteString("📂 Мои документы\n\n")
	for _, doc := range docs {
		fmt.Fprintf(&text, "• %s — %s", shorten(doc.Filename, 68), fileStatus(doc.Status))
		switch {
		case doc.Status == "ready":
			fmt.Fprintf(&text, " · %d фрагм.", doc.Chunks)
		case doc.Error != "":
			text.WriteString(" · " + shorten(doc.Error, 45))
		}
		fmt.Fprintf(&text, "\n  Код: %s\n", doc.ID.String()[:8])
	}
	text.WriteString("\nСпросить по файлам — /doc вопрос\nУдалить файл — /forget код")
	return text.String(), nil
}

func (f *telegramFeatures) forget(ctx context.Context, owner knowledge.TelegramOwner, code string) (string, error) {
	id, err := uuid.Parse(code)
	if err != nil {
		if len(code) != 8 {
			return "🗑 Удаление файла\n\nВозьмите код из /files и отправьте /forget код.", nil
		}
		docs, err := f.knowledge.ListTelegram(ctx, owner)
		if err != nil {
			return "", err
		}
		for _, doc := range docs {
			if strings.EqualFold(doc.ID.String()[:8], code) {
				if id != uuid.Nil {
					return "У нескольких файлов совпал короткий код. Пришлите полный UUID документа.", nil
				}
				id = doc.ID
			}
		}
	}
	err = f.knowledge.DeleteTelegram(ctx, owner, id)
	if errors.Is(err, knowledgedomain.ErrNotFound) {
		return "В списке ваших документов такого файла нет. Проверьте код в /files.", nil
	}
	if err != nil {
		return "", err
	}
	return "🗑 Файл удалён\n\nДокумент и все его фрагменты убраны из личной базы.", nil
}

func (f *telegramFeatures) askDocument(ctx context.Context, owner knowledge.TelegramOwner, question string) (string, error) {
	if question == "" {
		return fileHelp, nil
	}
	docs, err := f.knowledge.ListTelegram(ctx, owner)
	if err != nil {
		return "", err
	}
	for _, doc := range docs {
		if doc.Status == "ready" {
			answerCtx, cancel := context.WithTimeout(ctx, 40*time.Second)
			defer cancel()
			answer, err := f.rag.Answer(answerCtx, rag.Request{
				TenantID: owner.TenantID, Scope: kernel.KnowledgeScope{BotID: owner.BotID, TelegramUser: owner.UserID},
				Question: shorten(question, 1600), Threshold: 0.45,
			})
			var limited *limits.Exceeded
			switch {
			case errors.As(err, &limited):
				return "Лимит ответов исчерпан. Попробуйте позже.", nil
			case errors.Is(err, context.DeadlineExceeded) || answer.Reason == "model_unavailable":
				return "⏳ Модель сейчас недоступна\n\nПопробуйте задать вопрос по файлам чуть позже.", nil
			case errors.Is(err, ragdomain.ErrInvalidQuestion):
				return fileHelp, nil
			case err != nil:
				return "", err
			case answer.Handoff:
				return "🔎 В ваших файлах нет подходящего ответа\n\nУточните формулировку или загрузите ещё один документ.", nil
			default:
				return "📖 По вашим документам\n\n" + shorten(answer.Text, 2700) + answerSources(answer.Sources), nil
			}
		}
	}
	if len(docs) > 0 {
		return "⏳ Пока нет готовых документов\n\nСтатус индексации и возможные ошибки видны в /files.", nil
	}
	return fileHelp, nil
}

func (f *telegramFeatures) send(ctx context.Context, msg tgdomain.Inbound, text string, style channel.Presentation) error {
	// Commands and file questions only send short human-readable content.
	_, err := f.telegram.Send(ctx, msg.BotID, msg.Message.ChatID, shorten(text, 1950), style)
	if errors.Is(err, tgdomain.ErrChatUnavailable) || errors.Is(err, tgdomain.ErrBotUnavailable) {
		return nil
	}
	return err
}

func answerSources(sources []kernel.Source) string {
	var text strings.Builder
	for i, source := range sources {
		if i == 0 {
			text.WriteString("\n\n📚 Источники")
		}
		fmt.Fprintf(&text, "\n[%d] %s", i+1, shorten(source.Title, 100))
	}
	return text.String()
}

func fileStatus(status string) string {
	switch status {
	case "ready":
		return "готов"
	case "failed":
		return "ошибка"
	case "indexing":
		return "индексируется"
	default:
		return "в очереди"
	}
}

func botLink(username string) string {
	if username == "" || strings.ContainsFunc(username, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_')
	}) {
		return ""
	}
	return "https://t.me/" + username
}

func shorten(text string, limit int) string {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) > limit {
		return strings.TrimSpace(string(runes[:limit-1])) + "…"
	}
	return string(runes)
}
