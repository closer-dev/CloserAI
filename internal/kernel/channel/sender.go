// Package channel defines outbound communication independent of the Telegram API.
package channel

import (
	"context"
	"time"

	"github.com/google/uuid"
)

type Sender interface {
	Typing(ctx context.Context, botID uuid.UUID, chatID int64)
	Send(ctx context.Context, botID uuid.UUID, chatID int64, text string, presentation Presentation) (int64, error)
}

const (
	FilesButton     = "📂 Мои файлы"
	ShareButton     = "↗️ Использовать в чате"
	TestFilesButton = "🧪 Файлы для теста"
)

type ButtonStyle string

const (
	Primary ButtonStyle = "primary"
	Success ButtonStyle = "success"
	Danger  ButtonStyle = "danger"
)

type Action struct {
	Callback    string
	Label       string
	Style       ButtonStyle
	URL         string
	InlineQuery *string
}

type TextStyle uint8

const (
	TextPlain TextStyle = iota
	TextHeading
	TextQuote
	TextCode
)

// Presentation contains optional controls supported by the channel.
type Presentation struct {
	WelcomePhoto bool
	Keyboard     [][]string
	Styles       map[string]ButtonStyle
	BoldHeading  bool
	Sections     []TextStyle
	ReplyTo      int64
	ThreadID     int64
	Actions      [][]Action
}

// RateLimit is a temporary send failure with the delay supplied by the channel.
type RateLimit struct{ After time.Duration }

func (e *RateLimit) Error() string { return "channel rate limited for " + e.After.String() }

// NotSent means the channel explicitly rejected the request. Transport errors
// must not use this wrapper: their delivery outcome may be unknown.
type NotSent struct{ Err error }

func (e *NotSent) Error() string { return e.Err.Error() }
func (e *NotSent) Unwrap() error { return e.Err }
