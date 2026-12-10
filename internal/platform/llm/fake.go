package llm

import "context"

// Fake is a provider with scripted responses for tests in other packages.
type Fake struct {
	ChatFunc  func(context.Context, []Message, ChatOptions) (string, error)
	EmbedFunc func(context.Context, []string) ([][]float32, error)
}

func (f Fake) Chat(ctx context.Context, messages []Message, options ChatOptions) (string, error) {
	if f.ChatFunc == nil {
		return "", ErrUnavailable
	}
	return f.ChatFunc(ctx, messages, options)
}

func (f Fake) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if f.EmbedFunc == nil {
		return nil, ErrUnavailable
	}
	return f.EmbedFunc(ctx, texts)
}
