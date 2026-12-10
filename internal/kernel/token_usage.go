package kernel

// TokenUsage counts generation tokens reported by the upstream API. Completion
// tokens may include reasoning. Total is the provider's own combined count.
type TokenUsage struct {
	Prompt     int `json:"prompt_tokens"`
	Completion int `json:"completion_tokens"`
	Total      int `json:"total_tokens"`
}
