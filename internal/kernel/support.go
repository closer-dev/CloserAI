package kernel

import "github.com/google/uuid"

// SupportChat identifies a private, tenant-scoped conversation already locked by the inbox.
type SupportChat struct {
	EpisodeID                                   uuid.UUID
	TenantID, BotID, CustomerID, ConversationID uuid.UUID
	ChatID                                      int64
	Status                                      ConversationStatus
}
type Episode struct {
	ID                         uuid.UUID
	Question, Answer           int64
	Reason                     string
	Series, Unresolved, Queued bool
}

const LookupPrefix = "🔒 Личные данные\n"

type SupportReply struct {
	Lookup    string
	EpisodeID uuid.UUID
	Text      string
	Buttons   [][]string
	Handoff   bool
}
