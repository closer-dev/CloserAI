package domain

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

var ErrNotFound = errors.New("knowledge: document not found")
var ErrIndexRetry = errors.New("повтор доступен только после временной ошибки индексации")

type Document struct {
	ID             uuid.UUID `json:"id"`
	Title          string    `json:"title"`
	Filename       string    `json:"filename"`
	Status         string    `json:"status"`
	Error          string    `json:"error,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
	Published      bool      `json:"published"`
	Chunks         int64     `json:"chunks,omitempty"`
	IndexRetryable bool      `json:"index_retryable,omitempty"`
}
