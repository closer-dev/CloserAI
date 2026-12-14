package domain

import (
	"context"
	"github.com/google/uuid"
)

type State struct {
	Status    string  `json:"status"`
	Attempts  int     `json:"attempts"`
	ErrorCode string  `json:"error_code,omitempty"`
	Result    *Result `json:"result,omitempty"`
}

// Reader is the authorized HTTP adapter's tenant-scoped service port.
type Reader interface {
	Get(context.Context, uuid.UUID, uuid.UUID) (State, error)
}
