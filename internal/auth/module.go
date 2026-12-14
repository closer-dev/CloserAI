// Package auth — ограниченный контекст «Доступ»: регистрация компании, вход,
// JWT в httpOnly cookie, роли, подтверждение email, сотрудники компании.
//
// Слои: domain (модель и порты) → app (сценарии) → infra (БД, JWT, почта)
// и api (HTTP). Этот файл — composition root контекста.
package auth

import (
	"github.com/jackc/pgx/v5/pgxpool"

	"closerai/internal/auth/api"
	"closerai/internal/auth/app"
	"closerai/internal/auth/infra/notify"
	"closerai/internal/auth/infra/postgres"
	"closerai/internal/auth/infra/security"
	"closerai/internal/platform/limits"
	"closerai/internal/platform/mailer"
	"github.com/gin-gonic/gin"
)

type Deps struct {
	Pool         *pgxpool.Pool
	Tx           app.TxManager
	Tenants      app.TenantCreator
	Mailer       mailer.Sender
	JWTSecret    string
	SecureCookie bool
	PublicURL    string
}

type Module struct {
	Service *app.Service
	// Handler даёт Routes, Middleware; FromContext и RequireRole — в пакете api.
	*api.Handler
}

func New(d Deps) (*Module, error) {
	resets := postgres.NewPasswordResetRepository(d.Pool)
	svc, err := app.NewService(app.Deps{
		Resets:        resets,
		ResetNotifier: notify.NewEmail(d.Mailer).WithPublicURL(d.PublicURL),
		Tx:            d.Tx,
		Users:         postgres.NewUserRepository(d.Pool),
		Codes:         postgres.NewEmailCodeRepository(d.Pool),
		Tenants:       d.Tenants,
		Hasher:        security.Bcrypt{},
		Tokens:        security.NewJWT(d.JWTSecret),
		CodeGen:       security.NewHMACCodes(d.JWTSecret),
		Notifier:      notify.NewEmail(d.Mailer),
	})
	if err != nil {
		return nil, err
	}
	h := api.NewHandler(svc, api.Config{SecureCookie: d.SecureCookie, SessionTTL: security.TokenTTL, ResetLimiter: &limits.Store{Pool: d.Pool}, ClientIP: func(c *gin.Context) string { return c.ClientIP() }})
	return &Module{Service: svc, Handler: h}, nil
}
