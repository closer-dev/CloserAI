package notify_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"closerai/internal/auth/domain"
	"closerai/internal/auth/infra/notify"
	"closerai/internal/platform/mailer"
	"github.com/stretchr/testify/require"
)

type captureMail struct{ messages []mailer.Message }

func (s *captureMail) Send(_ context.Context, message mailer.Message) error {
	s.messages = append(s.messages, message)
	return nil
}

func TestPasswordResetLinkKeepsTokenOutOfRequestURL(t *testing.T) {
	sender := &captureMail{}
	token := strings.Repeat("a", 43)
	notifier := notify.NewEmail(sender).WithPublicURL("https://support.example.com/")
	require.NoError(t, notifier.SendPasswordReset(context.Background(), domain.User{Email: "user@example.com"}, token))
	require.Len(t, sender.messages, 1)
	message := sender.messages[0]
	require.Equal(t, "user@example.com", message.To)
	for _, line := range strings.Split(message.Text, "\n") {
		if !strings.HasPrefix(line, "https://") {
			continue
		}
		link, err := url.Parse(line)
		require.NoError(t, err)
		require.Equal(t, "support.example.com", link.Host)
		require.Equal(t, "/reset-password/", link.Path)
		require.Equal(t, token, link.Fragment)
		require.Empty(t, link.RawQuery)
		require.NotContains(t, link.RequestURI(), token)
		return
	}
	t.Fatal("reset email must contain a usable link")
}

func TestPasswordResetRejectsInvalidLinkOrigin(t *testing.T) {
	for _, base := range []string{"javascript:alert(1)", "https://user:pass@example.com", "/relative"} {
		sender := &captureMail{}
		err := notify.NewEmail(sender).WithPublicURL(base).SendPasswordReset(context.Background(), domain.User{}, "secret")
		require.Error(t, err)
		require.Empty(t, sender.messages)
		require.NotContains(t, err.Error(), "secret")
	}
}
