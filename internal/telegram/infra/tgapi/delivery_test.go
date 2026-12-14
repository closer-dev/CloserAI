package tgapi

import (
	"context"
	"errors"
	"testing"

	"closerai/internal/kernel/channel"
	"github.com/stretchr/testify/require"
)

func TestSendDistinguishesRejectionFromUnknownDelivery(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		code       int
		rejected   bool
	}{
		{"explicit rejection", `{"ok":false,"error_code":503,"description":"temporarily unavailable"}`, 503, true},
		{"broken response", `upstream disconnected`, 503, false},
		{"success without receipt", `{"ok":true,"result":{}}`, 200, false},
		{"unreadable receipt", `{"ok":true,"result":{"message_id":"invalid"}}`, 200, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := serve(t, func(string, map[string]any) (int, string) { return tc.code, tc.body })
			_, err := client.SendMessage(context.Background(), token, 42, "answer")
			require.Error(t, err)
			var rejected *channel.NotSent
			require.Equal(t, tc.rejected, errors.As(err, &rejected))
			require.NotContains(t, err.Error(), token)
		})
	}
}
