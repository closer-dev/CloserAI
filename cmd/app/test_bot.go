package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	botapp "closerai/internal/bot/app"
	botdomain "closerai/internal/bot/domain"
	"closerai/internal/platform/config"
)

var testTenantID = uuid.MustParse("0dea743b-0cb6-4d9d-9e9b-d07e3d39a589")

func configureTestBot(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, mods *modules) error {
	token, err := botdomain.NormalizeToken(cfg.TelegramBotToken)
	if err != nil {
		return err
	}
	idPart, _, _ := strings.Cut(token, ":")
	botID, err := strconv.ParseInt(idPart, 10, 64)
	if err != nil {
		return botdomain.ErrInvalidToken
	}

	tenantID := testTenantID
	owner := strings.ToLower(strings.TrimSpace(cfg.TelegramBotOwnerEmail))
	if owner != "" {
		err := pool.QueryRow(ctx, `SELECT tenant_id FROM users WHERE email=$1 AND role='owner' AND email_verified_at IS NOT NULL`, owner).Scan(&tenantID)
		if errors.Is(err, pgx.ErrNoRows) {
			return errors.New("TG_BOT_OWNER_EMAIL должен принадлежать подтверждённому владельцу компании")
		}
		if err != nil {
			return err
		}
		// Allow attaching a freshly connected demo bot to a real local account.
		// Keep existing conversations in their original company.
		_, err = pool.Exec(ctx, `UPDATE bots b SET tenant_id = $1
			WHERE b.tg_bot_id = $2 AND b.tenant_id = $3
			AND NOT EXISTS (SELECT 1 FROM conversations c WHERE c.bot_id = b.id)`,
			tenantID, botID, testTenantID)
		if err != nil {
			return err
		}
	} else {
		_, err := pool.Exec(ctx, `INSERT INTO tenants (id, name) VALUES ($1, 'CloserAI · Telegram demo') ON CONFLICT (id) DO NOTHING`, tenantID)
		if err != nil {
			return err
		}
	}

	bots, err := mods.Bot.Service.List(ctx, tenantID)
	if err != nil {
		return err
	}
	for _, b := range bots {
		if b.TgBotID != botID {
			continue
		}
		creds, err := mods.Bot.Service.Credentials(ctx, b.ID)
		if err != nil {
			return err
		}
		if creds.Token != token {
			if _, err = mods.Bot.Service.Update(ctx, tenantID, b.ID, botapp.UpdateInput{Token: &token}); err != nil {
				return err
			}
		}
		slog.Info("тестовый Telegram-бот подключён", "username", b.Username)
		return mods.Telegram.SetupSupportProfile(ctx, token)
	}
	b, err := mods.Bot.Service.Connect(ctx, tenantID, botapp.ConnectInput{Token: token})
	if err != nil {
		return fmt.Errorf("подключение тестового бота: %w", err)
	}
	slog.Info("тестовый Telegram-бот подключён", "username", b.Username)
	return mods.Telegram.SetupSupportProfile(ctx, token)
}
