package main

import (
	"context"
	"fmt"
	"time"

	"closerai/internal/platform/limits"
	tgapp "closerai/internal/telegram/app"
	tgdomain "closerai/internal/telegram/domain"
)

func telegramAdmission(store *limits.Store) tgapp.Admission {
	return func(ctx context.Context, bot tgdomain.Credentials, u tgdomain.Update) (bool, error) {
		// Inline search does not call generation; still bound bot-wide traffic.
		keys := []struct {
			key string
			n   int
		}{{"tg:bot:" + bot.BotID.String(), 120}}
		if u.Message != nil && u.Message.From != nil {
			keys = append(keys, struct {
				key string
				n   int
			}{fmt.Sprintf("tg:sender:%s:%d", bot.BotID, u.Message.From.ID), 20})
		}
		for _, rule := range keys {
			wait, err := store.Allow(ctx, rule.key, rule.n, time.Minute)
			if err != nil {
				return false, err
			}
			if wait > 0 {
				return false, nil
			}
		}
		return true, nil
	}
}
