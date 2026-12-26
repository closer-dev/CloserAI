package support

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"closerai/internal/kernel"
	"closerai/internal/platform/httpx"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func (s *Service) putOrder(c *gin.Context) {
	var v struct {
		Status   string     `json:"status" binding:"required,max=240"`
		Tracking string     `json:"tracking" binding:"max=240"`
		Expected string     `json:"expected" binding:"max=240"`
		Snapshot *time.Time `json:"snapshot_at"`
		Revision int64      `json:"revision" binding:"min=1"`
	}
	if !body(c, &v) {
		return
	}
	ref := strings.TrimSpace(c.Param("ref"))
	if v.Snapshot != nil && v.Snapshot.After(time.Now()) || len(ref) > 96 || ref == "" || strings.TrimSpace(v.Status) == "" {
		invalid(c, "укажите номер и статус заказа")
		return
	}
	var id uuid.UUID
	err := s.pool.QueryRow(c.Request.Context(), `INSERT INTO support_orders(bot_id,reference,status,tracking,expected,revision,snapshot_at) VALUES($1,$2,$3,$4,$5,$6,$7)
	ON CONFLICT(bot_id,reference) DO UPDATE SET status=excluded.status,tracking=excluded.tracking,expected=excluded.expected,revision=excluded.revision,snapshot_at=excluded.snapshot_at
	WHERE support_orders.revision<excluded.revision OR (support_orders.revision=excluded.revision AND support_orders.snapshot_at IS NOT DISTINCT FROM excluded.snapshot_at AND (support_orders.status,support_orders.tracking,support_orders.expected)=(excluded.status,excluded.tracking,excluded.expected))
	RETURNING id`, botID(c), ref, v.Status, v.Tracking, v.Expected, v.Revision, v.Snapshot).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = httpx.NewError(409, "устаревшая или противоречивая версия заказа")
	}
	reply(c, gin.H{"id": id}, err)
}
func (s *Service) createClaim(ctx context.Context, bot uuid.UUID, staff *uuid.UUID, ref string) (string, error) {
	var raw [24]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw[:])
	digest := sha256.Sum256([]byte(token))
	var username string
	err := s.tx.Do(ctx, func(ctx context.Context) error {
		q := s.q(ctx)
		if err := q.QueryRow(ctx, "SELECT username FROM bots WHERE id=$1 FOR UPDATE", bot).Scan(&username); err != nil {
			return err
		}
		var order *uuid.UUID
		if staff == nil {
			var id uuid.UUID
			err := q.QueryRow(ctx, "SELECT id FROM support_orders WHERE bot_id=$1 AND reference=$2 AND customer_id IS NULL", bot, ref).Scan(&id)
			if err != nil {
				return err
			}
			order = &id
		}
		_, err := q.Exec(ctx, "DELETE FROM support_claims WHERE bot_id=$1 AND (staff_id=$2 OR order_id=$3 OR expires_at<=now())", bot, staff, order)
		if err != nil {
			return err
		}
		_, err = q.Exec(ctx, "INSERT INTO support_claims(digest,bot_id,staff_id,order_id,expires_at) VALUES($1,$2,$3,$4,now()+interval '30 minutes')", digest[:], bot, staff, order)
		return err
	})
	return "https://t.me/" + username + "?start=claim_" + token, err
}

// Claim consumes a short-lived proof in the inbound transaction, before the
// user message is written to the conversation history.
func (s *Service) Claim(ctx context.Context, c kernel.SupportChat, text string) (string, error) {
	fields := strings.Fields(text)
	if len(fields) != 2 || strings.Split(fields[0], "@")[0] != "/start" || !strings.HasPrefix(fields[1], "claim_") {
		return text, nil
	}
	d := sha256.Sum256([]byte(strings.TrimPrefix(fields[1], "claim_")))
	var staff, order *uuid.UUID
	err := s.q(ctx).QueryRow(ctx, "DELETE FROM support_claims WHERE digest=$1 AND bot_id=$2 AND expires_at>now() RETURNING staff_id,order_id", d[:], c.BotID).Scan(&staff, &order)
	if errors.Is(err, pgx.ErrNoRows) {
		return "/claim_invalid", nil
	}
	if err != nil {
		return "", err
	}
	if staff != nil {
		_, err = s.q(ctx).Exec(ctx, "DELETE FROM support_staff WHERE bot_id=$1 AND (user_id=$2 OR chat_id=$3)", c.BotID, staff, c.ChatID)
		if err != nil {
			return "", err
		}
		_, err = s.q(ctx).Exec(ctx, "INSERT INTO support_staff(bot_id,user_id,chat_id) VALUES($1,$2,$3)", c.BotID, staff, c.ChatID)
		return "/staff_linked", err
	}
	_, err = s.q(ctx).Exec(ctx, "UPDATE support_orders SET customer_id=$1 WHERE bot_id=$2 AND id=$3 AND customer_id IS NULL", c.CustomerID, c.BotID, order)
	return "/orders", err
}
func (s *Service) orders(ctx context.Context, c kernel.SupportChat, reference string) (kernel.SupportReply, error) {
	rows, err := s.q(ctx).Query(ctx, "SELECT reference,status,tracking,expected,snapshot_at FROM support_orders WHERE bot_id=$1 AND customer_id=$2 AND ($3='' OR lower(reference)=lower($3)) ORDER BY reference LIMIT 30", c.BotID, c.CustomerID, reference)
	if err != nil {
		return kernel.SupportReply{}, err
	}
	defer rows.Close()
	var entries []string
	for rows.Next() {
		var ref, status, tracking, expected string
		var stamp *time.Time
		if err := rows.Scan(&ref, &status, &tracking, &expected, &stamp); err != nil {
			return kernel.SupportReply{}, err
		}
		entry := fmt.Sprintf("Заказ %s · %s", ref, status)
		if tracking != "" {
			entry += "\nТрек: " + tracking
		}
		if expected != "" {
			entry += "\nОжидается: " + expected
		}
		if stamp != nil {
			entry += "\nДанные на " + stamp.UTC().Format("02.01.2006 15:04 UTC")
			if time.Since(*stamp) > 24*time.Hour {
				entry += ". Уточните актуальный статус у сотрудника."
			}
		}
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return kernel.SupportReply{}, err
	}
	if len(entries) == 0 && reference != "" {
		return say("В этом чате нет привязанного заказа с таким номером. Откройте личную ссылку из подтверждения покупки."), nil
	}
	if len(entries) == 0 {
		return say("Откройте личную ссылку из подтверждения заказа, чтобы привязать его и увидеть статус."), nil
	}
	return say(strings.Join(entries, "\n\n")), nil
}

const personalShipment = `(?:мой заказ|моя посылка|мою посылку)`
const arrival = `(?:прид[её]т|приедет|прибудет|доставят|привезут|будет доставлен[а]?)`

var orderQuestion = regexp.MustCompile(`(?i)(?:где (?:мой |моя )?(?:заказ|посылка)|(?:статус|статусе) моего заказа|отследить мой заказ|когда (?:мне )?(?:` +
	arrival + ` ` + personalShipment + `|` + personalShipment + ` ` + arrival + `))(?:$|[^\pL])`)

var orderReference = regexp.MustCompile(`(?i)(?:заказ(?:а)?|посылк[аи])\s+(?:[№#]\s*)?([\pL_0-9-]*[0-9][\pL_0-9-]*)`)
