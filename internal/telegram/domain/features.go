package domain

import (
	"closerai/internal/kernel/channel"
	"strings"
)

const (
	FileReceivedHeading          = "📎 Файл принят"
	ChatGroup           ChatType = "group"
	ChatSupergroup      ChatType = "supergroup"
)

type InlineQuery struct {
	ID   string
	Text string
}

type InlineArticle struct {
	ID          string
	Title       string
	Description string
	Text        string
}

type OutgoingFile struct {
	Name    string
	Content string
}

type File struct {
	ID   string
	Name string
	Size int64
}

func (m Message) GroupQuestion(bot Credentials) (string, bool) {
	if (m.ChatType != ChatGroup && m.ChatType != ChatSupergroup) || m.From == nil || m.From.IsBot || m.Document != nil {
		return "", false
	}
	text := strings.TrimSpace(m.Text)
	first := strings.Fields(text)
	if len(first) == 0 {
		return "", false
	}
	head := strings.ToLower(strings.TrimRight(first[0], ":,"))
	name := strings.ToLower(bot.Username)
	if head == "/ask" || (name != "" && (head == "/ask@"+name || head == "@"+name)) {
		return strings.TrimSpace(text[len(first[0]):]), true
	}
	if strings.HasPrefix(head, "/") {
		return "", false
	}
	if bot.TgBotID > 0 && m.ReplyToBotID == bot.TgBotID {
		return text, true
	}
	return "", false
}

func (m Message) PrivateAction() (string, string) {
	if m.ChatType != ChatPrivate {
		return "", ""
	}
	if m.Document != nil {
		return "upload", ""
	}
	if m.Text == channel.FilesButton {
		return "files", ""
	}
	if m.Text == channel.TestFilesButton {
		return "testfiles", ""
	}
	if m.Text == channel.ShareButton {
		return "share", ""
	}
	text := strings.TrimSpace(m.Text)
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return "", ""
	}
	command, _, _ := strings.Cut(strings.ToLower(fields[0]), "@")
	argument := strings.TrimSpace(text[len(fields[0]):])
	switch command {
	case "/doc", "/files", "/forget", "/filehelp", "/share", "/testfiles":
		return command[1:], argument
	case "/start":
		if argument == "files" {
			return "filehelp", ""
		}
	}
	if !strings.HasPrefix(command, "/") && strings.HasPrefix(m.ReplyText, FileReceivedHeading+"\n") {
		return "doc", text
	}
	return "", ""
}
