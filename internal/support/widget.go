package support

import (
	"context"
	"errors"

	"crypto/sha256"
	"encoding/json"
	"strings"
	"time"

	"closerai/internal/kernel"
	"closerai/internal/platform/httpx"
	"closerai/internal/platform/limits"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Site visitors have no Telegram identity. A private, expiring ticket grants
// access to one conversation only. System messages, tools and files stay private.
func (s *Service) WidgetRoutes(r gin.IRouter, store *limits.Store) {
	g := r.Group("/api/widget/:site", func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		site, err := uuid.Parse(c.Param("site"))
		if err != nil {
			httpx.Fail(c, httpx.ErrNotFound)
			return
		}
		var bot, tenant uuid.UUID
		err = s.pool.QueryRow(c.Request.Context(), `SELECT b.id,b.tenant_id FROM support_widgets w JOIN bots b ON w.bot_id=b.id WHERE w.public_id=$1 AND b.is_active`, site).Scan(&bot, &tenant)
		if err != nil {
			reply(c, nil, err)
			return
		}
		if c.Request.Method == "GET" && len(c.GetHeader("X-Chat-Ticket")) != 72 {
			httpx.Fail(c, httpx.ErrNotFound)
			return
		}
		if c.Request.Method == "POST" {
			if store == nil {
				httpx.Fail(c, httpx.ErrForbidden)
				return
			}
			for key, n := range map[string]int{"bot/" + bot.String(): 120, "visitor/" + bot.String() + "/" + c.ClientIP(): 20} {
				wait, err := store.Allow(c.Request.Context(), "widget/"+key, n, time.Minute)
				if err != nil {
					httpx.Fail(c, err)
					return
				}
				if wait > 0 {
					httpx.Fail(c, &limits.Exceeded{RetryAfter: wait})
					return
				}
			}
		}
		c.Set("site", site)
		c.Set("support_bot", bot)
		c.Set("tenant", tenant)
	})
	g.POST("", func(c *gin.Context) {
		var in struct {
			Text string `json:"text" binding:"required,max=1500"`
		}
		if !body(c, &in) {
			return
		}
		in.Text = strings.TrimSpace(in.Text)
		if in.Text == "" || strings.ContainsRune(in.Text, 0) {
			invalid(c, "Введите сообщение")
			return
		}
		b, t, site := botID(c), c.MustGet("tenant").(uuid.UUID), c.MustGet("site").(uuid.UUID)
		ticket := c.GetHeader("X-Chat-Ticket")
		create := ticket == ""
		if create {
			ticket = uuid.NewString() + uuid.NewString()
		}
		hash := sha256.Sum256([]byte(ticket))
		err := s.tx.Do(c.Request.Context(), func(ctx context.Context) error {
			q := s.q(ctx)
			var check uuid.UUID
			if err := q.QueryRow(ctx, "SELECT public_id FROM support_widgets WHERE public_id=$1 FOR SHARE", site).Scan(&check); err != nil {
				return err
			}
			var chat uuid.UUID
			state := "bot"
			if create {
				var user uuid.UUID
				if err := q.QueryRow(ctx, `INSERT INTO customers(tenant_id,tg_user_id,first_name) VALUES($1,-nextval('site_customer_seq'),'Посетитель сайта') RETURNING id`, t).Scan(&user); err != nil {
					return err
				}
				if err := q.QueryRow(ctx, `INSERT INTO conversations(tenant_id,bot_id,customer_id) VALUES($1,$2,$3) RETURNING id`, t, b, user).Scan(&chat); err != nil {
					return err
				}
				if _, err := q.Exec(ctx, `INSERT INTO support_visitors(conversation_id,public_id,ticket,expires_at) VALUES($1,$2,$3,now()+interval '7 days')`, chat, site, hash[:]); err != nil {
					return err
				}
			} else {
				err := q.QueryRow(ctx, `SELECT c.id,c.status FROM support_visitors v JOIN conversations c ON v.conversation_id=c.id WHERE v.ticket=$1 AND v.public_id=$2 AND v.expires_at>now() AND c.bot_id=$3 FOR UPDATE OF c,v`, hash[:], site, b).Scan(&chat, &state)
				if err != nil {
					return err
				}
				if state == "closed" {
					return httpx.NewError(409, "Диалог закрыт")
				}
			}
			if _, err := q.Exec(ctx, "INSERT INTO messages(conversation_id,sender,text) VALUES($1,'customer',$2)", chat, in.Text); err != nil {
				return err
			}
			if state == "bot" {
				rule, err := s.flow(ctx, b, in.Text)
				if err != nil {
					return err
				}
				if rule.Action == "" {
					learned, err := s.learned(ctx, b, in.Text)
					if err != nil {
						return err
					}
					if learned != "" {
						rule.Action = "reply"
						rule.Answer = learned
					}
				}
				answer := rule.Answer
				if rule.Action != "reply" {
					state = "waiting_operator"
					answer = "Вопрос передан специалисту. Ответ появится здесь."
					if err := s.Status(ctx, kernel.SupportChat{BotID: b, TenantID: t, ConversationID: chat}, kernel.StatusWaitingOperator, "Вопрос с сайта"); err != nil {
						return err
					}
				}
				if _, err = q.Exec(ctx, "INSERT INTO messages(conversation_id,sender,text) VALUES($1,'bot',$2)", chat, answer); err != nil {
					return err
				}
			}
			_, err := q.Exec(ctx, "UPDATE conversations SET status=$2,last_message_at=clock_timestamp() WHERE id=$1", chat, state)
			return err
		})
		reply(c, gin.H{"ticket": ticket}, err)
	})
	g.GET("", func(c *gin.Context) {
		hash := sha256.Sum256([]byte(c.GetHeader("X-Chat-Ticket")))
		var snapshot []byte
		err := s.pool.QueryRow(c.Request.Context(), `SELECT jsonb_build_object('closed',c.status='closed','messages',(SELECT jsonb_agg(a ORDER BY a.id) FROM (SELECT id,sender,text FROM messages WHERE conversation_id=c.id AND sender IN ('customer','operator','bot') ORDER BY id DESC LIMIT 100)a)) FROM support_visitors v JOIN conversations c ON c.id=v.conversation_id WHERE v.ticket=$1 AND v.public_id=$2 AND c.bot_id=$3 AND v.expires_at>now()`, hash[:], c.MustGet("site"), botID(c)).Scan(&snapshot)
		reply(c, json.RawMessage(snapshot), err)
	})
}

// Invalidate sessions and remove undeliverable chats from the queue together.
// Retain messages, outstanding tasks and return history.
func (s *Service) expireVisitors(ctx context.Context, bot *uuid.UUID) error {
	return s.tx.Do(ctx, func(ctx context.Context) error {
		q := s.q(ctx)
		if bot != nil {
			var id uuid.UUID
			err := q.QueryRow(ctx, "SELECT public_id FROM support_widgets WHERE bot_id=$1 FOR UPDATE", *bot).Scan(&id)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
		}
		_, err := q.Exec(ctx, `WITH expired AS (
 DELETE FROM support_visitors v USING support_widgets w
 WHERE v.public_id=w.public_id AND (($1::uuid IS NULL AND expires_at<=now()) OR w.bot_id=$1)
 RETURNING v.conversation_id
 ), retired AS (
 UPDATE conversations SET status='closed',assigned_user_id=NULL,closed_at=now()
 WHERE id IN (SELECT conversation_id FROM expired) AND status<>'closed' RETURNING id
 ) DELETE FROM support_handoffs h USING retired r WHERE h.conversation_id=r.id`, bot)
		if err == nil && bot != nil {
			_, err = q.Exec(ctx, "DELETE FROM support_widgets WHERE bot_id=$1", *bot)
		}
		return err
	})
}
