// Package notify — доставка кодов подтверждения пользователю по почте.
package notify

import (
	"context"
	"fmt"
	"net/url"
	"time"

	"closerai/internal/auth/domain"
	"closerai/internal/platform/mailer"
)

type Email struct {
	mail      mailer.Sender
	publicURL string
}

func NewEmail(m mailer.Sender) *Email { return &Email{mail: m} }

// WithPublicURL configures links from trusted deployment configuration.
func (e *Email) WithPublicURL(base string) *Email {
	return &Email{mail: e.mail, publicURL: base}
}

func (e *Email) SendPasswordReset(ctx context.Context, u domain.User, token string) error {
	text := fmt.Sprintf("Токен восстановления пароля: %s\n\nТокен действует %d минут и может быть использован один раз. Если вы не запрашивали восстановление, проигнорируйте письмо.\n", token, int(domain.PasswordResetTTL/time.Minute))
	if e.publicURL != "" {
		base, err := url.Parse(e.publicURL)
		if err != nil || (base.Scheme != "https" && base.Scheme != "http") || base.Host == "" || base.User != nil {
			return fmt.Errorf("password reset: invalid public URL")
		}
		link := base.ResolveReference(&url.URL{Path: "/reset-password/", Fragment: token})
		text += "\nУстановите новый пароль по ссылке:\n" + link.String() + "\n"
	}
	return e.mail.Send(ctx, mailer.Message{
		To:      u.Email,
		Subject: "Восстановление пароля CloserAI",
		Text:    text,
	})
}

func (e *Email) SendVerifyCode(ctx context.Context, u domain.User, code string) error {
	return e.mail.Send(ctx, mailer.Message{
		To:      u.Email,
		Subject: "Код подтверждения CloserAI: " + code,
		Text: fmt.Sprintf("Здравствуйте, %s!\n\nВаш код подтверждения: %s\n\n"+
			"Код действует %d минут. Если вы не регистрировались в CloserAI, просто проигнорируйте это письмо.\n",
			u.Name, code, int(domain.CodeTTL/time.Minute)),
	})
}
