package app

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"closerai/internal/auth/domain"
)

type resetStore struct {
	issued             bool
	hash, password     string
	issueErr, resetErr error
	calls              int
}

func (r *resetStore) Issue(_ context.Context, _ domain.User, hash string) (bool, error) {
	r.calls++
	r.hash = hash
	return r.issued, r.issueErr
}
func (r *resetStore) Reset(_ context.Context, hash, password string) error {
	r.calls++
	r.hash, r.password = hash, password
	return r.resetErr
}

type resetMail struct {
	token string
	err   error
}

func (m *resetMail) SendPasswordReset(_ context.Context, _ domain.User, token string) error {
	m.token = token
	return m.err
}

func TestForgotPassword(t *testing.T) {
	ctx := context.Background()
	for _, name := range []string{"active", "unknown", "disabled", "cooldown", "mail failure", "store failure"} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			_, err := e.users.Create(ctx, domain.User{Email: "user@example.com", IsActive: name != "disabled"})
			require.NoError(t, err)
			store, mail := &resetStore{issued: name != "cooldown"}, &resetMail{}
			e.svc.Resets, e.svc.ResetNotifier = store, mail
			if name == "mail failure" {
				mail.err = errors.New("delivery failed")
			}
			if name == "store failure" {
				store.issueErr = errors.New("store failed")
			}
			email := " User@Example.com "
			if name == "unknown" {
				email = "unknown@example.com"
			}
			err = e.svc.ForgotPassword(ctx, email)
			if name == "store failure" {
				require.ErrorIs(t, err, store.issueErr)
				require.Empty(t, mail.token)
				return
			}
			require.NoError(t, err)
			if name == "unknown" || name == "disabled" || name == "cooldown" {
				require.Empty(t, mail.token)
				if name != "cooldown" {
					require.Zero(t, store.calls)
				}
				return
			}
			raw, err := base64.RawURLEncoding.DecodeString(mail.token)
			require.NoError(t, err)
			require.Len(t, raw, 32)
			require.Equal(t, ResetTokenHash(mail.token), store.hash)
			require.NotEqual(t, mail.token, store.hash)
		})
	}
}

func TestResetPasswordValidation(t *testing.T) {
	token := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	for _, tc := range []struct {
		token, password string
		want            error
	}{
		{"123456", "new-password", domain.ErrInvalidResetToken},
		{strings.Repeat("!", 43), "new-password", domain.ErrInvalidResetToken},
		{token, "short", domain.ErrInvalidPassword},
		{token, strings.Repeat("я", 37), domain.ErrInvalidPassword},
		{token, string([]byte{0xff}) + "password", domain.ErrInvalidPassword},
		{token, "новый-пароль", nil},
	} {
		e := newEnv(t)
		store := &resetStore{}
		e.svc.Resets = store
		err := e.svc.ResetPassword(context.Background(), tc.token, tc.password)
		if tc.want != nil {
			require.ErrorIs(t, err, tc.want)
			require.Zero(t, store.calls)
		} else {
			require.NoError(t, err)
			require.Equal(t, ResetTokenHash(token), store.hash)
			require.Equal(t, "h:"+tc.password, store.password)
		}
	}
	e := newEnv(t)
	store := &resetStore{resetErr: domain.ErrInvalidResetToken}
	e.svc.Resets = store
	require.ErrorIs(t, e.svc.ResetPassword(context.Background(), token, "new-password"), domain.ErrInvalidResetToken)
	e.svc.Hasher = failingPasswordHasher{}
	store.calls = 0
	require.EqualError(t, e.svc.ResetPassword(context.Background(), token, "new-password"), "hash failed")
	require.Zero(t, store.calls)
}
