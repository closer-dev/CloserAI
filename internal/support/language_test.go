package support

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"closerai/internal/platform/llm"
	"closerai/internal/platform/llm/ollama"
	"github.com/stretchr/testify/require"
)

func TestTranslationProtectsAmountsCodesAndLinks(t *testing.T) {
	for _, mutation := range []string{"keep", "duplicate", "missing", "extra number"} {
		t.Run(mutation, func(t *testing.T) {
			s := Service{model: llm.Fake{ChatFunc: func(_ context.Context, input []llm.Message, _ llm.ChatOptions) (string, error) {
				var p struct{ Text string }
				if err := json.Unmarshal([]byte(input[1].Content), &p); err != nil {
					return "", err
				}
				require.NotContains(t, p.Text, "AB-024")
				require.NotContains(t, p.Text, "1 500")
				require.NotContains(t, p.Text, "https")
				switch mutation {
				case "duplicate":
					return p.Text + " ⟦0⟧", nil
				case "missing":
					return "OK", nil
				case "extra number":
					return p.Text + " 100", nil
				}
				return p.Text, nil
			}}}
			original := "Заказ AB-024, цена 1 500 ₽, ссылка https://example.org/o/123"
			out, err := s.translate(context.Background(), original, "hy")
			if mutation == "keep" {
				require.NoError(t, err)
				require.Equal(t, original, out)
			} else {
				require.Error(t, err)
			}
		})
	}
}
func TestDefaultPolicyBoundaries(t *testing.T) {
	r := defaultChecks("Доставка бесплатная от 6 000 рублей")
	require.Len(t, r, 4)
	require.Contains(t, r[1].Question, "5999")
	require.Contains(t, r[2].Question, "6000")
	require.Contains(t, r[3].Question, "6001")
}
func TestConfiguredSpeech(t *testing.T) {
	url, path, want := os.Getenv("SUPPORT_TEST_SPEECH_URL"), os.Getenv("SUPPORT_TEST_SPEECH_FILE"), os.Getenv("SUPPORT_TEST_SPEECH_EXPECT")
	if url == "" || path == "" || want == "" {
		t.Skip("set SUPPORT_TEST_SPEECH_URL, FILE and EXPECT for an actual audio fixture")
	}
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	out, err := (Transcriber{Endpoint: url, Model: "local-test"}).Transcribe(context.Background(), data)
	require.NoError(t, err)
	require.Contains(t, strings.ToLower(out), strings.ToLower(want))
	t.Log(out)
}
func TestLocalTranslation(t *testing.T) {
	url, model := os.Getenv("SUPPORT_TEST_OLLAMA_URL"), os.Getenv("SUPPORT_TEST_TRANSLATION_MODEL")
	if url == "" || model == "" {
		t.Skip("optional local translation model")
	}
	provider, err := ollama.New(ollama.Config{URL: url, ChatModel: model, EmbedModel: "bge-m3"})
	require.NoError(t, err)
	s := Service{model: provider}
	out, err := s.translate(context.Background(), "Your order AB-125 is ready.", "ru")
	require.NoError(t, err)
	require.Contains(t, out, "AB-125")
	require.False(t, strings.HasPrefix(out, "{"), out)
	require.True(t, strings.Contains(strings.ToLower(out), "заказ"), out)
	t.Log(out)
}
