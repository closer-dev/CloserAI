package kernel

import "github.com/google/uuid"

// SupportChat identifies a private, tenant-scoped conversation already locked by the inbox.
type SupportChat struct {
	TenantID, BotID, CustomerID, ConversationID uuid.UUID
	ChatID                                      int64
	Status                                      ConversationStatus
}
type SupportReply struct {
	Text    string
	Buttons [][]string
	Handoff bool
}
