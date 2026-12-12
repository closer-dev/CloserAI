package domain

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"closerai/internal/kernel"
)

var ErrInvalidQuestion = errors.New("введите вопрос длиной до 4096 символов")

type Turn struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

type Request struct {
	Quotes       []string
	TenantID     uuid.UUID
	Scope        kernel.KnowledgeScope
	SystemPrompt string
	Threshold    float64
	History      []Turn
	Question     string
}

type Result struct {
	Usage        *kernel.TokenUsage `json:"usage,omitempty"`
	Text         string             `json:"answer"`
	Sources      []kernel.Source    `json:"sources"`
	Handoff      bool               `json:"handoff"`
	Reason       string             `json:"handoff_reason,omitempty"`
	FailureStage string             `json:"failure_stage,omitempty"`
}

type Service interface {
	AnswerSeries(context.Context, Request, []string) ([]kernel.ReplyPart, error)
	Answer(context.Context, Request) (Result, error)
}
