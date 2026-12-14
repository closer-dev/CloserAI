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

type Candidate struct {
	kernel.Source
	Rejected string `json:"rejected,omitempty"`
	Pass     int    `json:"pass"`
}
type SearchInfo struct {
	ContextTokens int         `json:"context_tokens"`
	Hits          bool        `json:"-"`
	Prompt        string      `json:"prompt"`
	Profile       string      `json:"profile"`
	Searches      int         `json:"searches"`
	Millis        int64       `json:"ms"`
	Threshold     float64     `json:"threshold"`
	Candidates    []Candidate `json:"candidates,omitempty"`
}
type Result struct {
	Search       SearchInfo         `json:"search"`
	Detail       string             `json:"detail,omitempty"`
	Cited        []kernel.Source    `json:"cited,omitempty"`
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
