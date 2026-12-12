package kernel

import "github.com/google/uuid"

// KnowledgeScope determines which documents a question may retrieve.
type KnowledgeScope struct {
	PreviewDocument uuid.UUID
	PublishedOnly   bool
	BotID           uuid.UUID
	TelegramUser    int64
}
