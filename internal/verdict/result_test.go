package verdict

import (
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
)

const valid = `{"resolved":true,"category":"доставка","sentiment":"neutral","summary":"Клиент получил ответ","needs_followup":false}`

func TestParse(t *testing.T) {
	r, err := Parse(valid)
	require.NoError(t, err)
	require.True(t, r.Resolved)
	for _, raw := range []string{strings.Replace(valid, `"resolved":true`, `"resolved":false,"resolved":true`, 1), `{}`, `null`, valid + ` {}`, "```json\n" + valid + "\n```", strings.Replace(valid, `"resolved":true,`, "", 1), strings.Replace(valid, `"resolved":true`, `"resolved":null`, 1), strings.Replace(valid, `"resolved":true`, `"resolved":"true"`, 1), strings.Replace(valid, `"neutral"`, `"angry"`, 1), strings.Replace(valid, `"доставка"`, `" "`, 1), strings.Replace(valid, `"needs_followup":false`, `"extra":1,"needs_followup":false`, 1), strings.Replace(valid, "Клиент получил ответ", strings.Repeat("a", 2001), 1), strings.Replace(valid, "доставка", strings.Repeat("a", 101), 1)} {
		_, err := Parse(raw)
		require.Error(t, err, raw)
	}
}
