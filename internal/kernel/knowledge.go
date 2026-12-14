package kernel

import "github.com/google/uuid"

// KnowledgeScope determines which documents a question may retrieve.
type KnowledgeScope struct {
	Audience        uuid.UUID // team library of this bot, independent of the personal BotID/user pair
	PreviewDocument uuid.UUID
	PublishedOnly   bool
	BotID           uuid.UUID
	TelegramUser    int64
}
