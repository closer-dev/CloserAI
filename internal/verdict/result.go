package verdict

import "closerai/internal/verdict/domain"

type Result = domain.Result
type State = domain.State

func Parse(raw string) (Result, error) { return domain.Parse(raw) }

func schema() any {
	return map[string]any{"type": "object", "additionalProperties": false, "required": []string{"resolved", "category", "sentiment", "summary", "needs_followup"}, "properties": map[string]any{
		"resolved": map[string]any{"type": "boolean"}, "needs_followup": map[string]any{"type": "boolean"},
		"category":  map[string]any{"type": "string", "minLength": 1, "maxLength": 100},
		"summary":   map[string]any{"type": "string", "minLength": 1, "maxLength": 2000},
		"sentiment": map[string]any{"type": "string", "enum": []string{"positive", "neutral", "negative"}}}}
}
