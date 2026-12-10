package tgapi

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"closerai/internal/kernel/channel"
)

func TestGuideSendsTelegramHTML(t *testing.T) {
	client := serve(t, func(method string, body map[string]any) (int, string) {
		require.Equal(t, "sendMessage", method)
		require.Equal(t, "HTML", body["parse_mode"])
		require.Equal(t, "<b>💬 Вопросы</b>\n\n<blockquote>&lt;Имя&gt; &amp; ответ</blockquote>\n\n<code>/doc Вопрос?</code>", body["text"])
		require.NotContains(t, body, "entities")
		require.Contains(t, body, "reply_markup")
		return 200, `{"ok":true,"result":{"message_id":23}}`
	})
	_, err := client.SendMessage(context.Background(), token, 42, "💬 Вопросы\n\n<Имя> & ответ\n\n/doc Вопрос?", channel.Presentation{
		Sections: []channel.TextStyle{channel.TextHeading, channel.TextQuote, channel.TextCode},
		Keyboard: [][]string{{channel.TestFilesButton}},
	})
	require.NoError(t, err)
}
