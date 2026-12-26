package domain

import "closerai/internal/kernel"

// ReturnRequest belongs to a single support conversation. Once submitted its
// order number and reason are immutable. The desk owns the conversation status.
type ReturnRequest struct {
	Number      int64
	Stage       string
	Step        string
	OrderNumber string
	Reason      string
	Status      kernel.ConversationStatus
}

const (
	ReturnOrder     = "order"
	ReturnReason    = "reason"
	ReturnReview    = "review"
	ReturnSubmitted = "submitted"
)

// ReturnPrompt is saved with the inbound message, before attempting delivery.
type ReturnPrompt struct {
	MessageID  int64
	TelegramID int64
	Body       string
	Keyboard   string
	Delivered  bool
}
