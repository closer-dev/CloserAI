package support

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"closerai/internal/kernel"
	"closerai/internal/platform/httpx"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type incidentForm struct {
	Title    string    `json:"title" binding:"required,max=120"`
	Details  string    `json:"details" binding:"required,max=1600"`
	Keywords []string  `json:"keywords" binding:"required,min=1,max=30,dive,min=2,max=100"`
	Next     time.Time `json:"next_update" binding:"required"`
}

func (s *Service) incidentRoutes(g *gin.RouterGroup, owner gin.HandlerFunc) {
	g.POST("/incidents", owner, func(c *gin.Context) {
		var v incidentForm
		if !body(c, &v) {
			return
		}
		if !v.Next.After(time.Now()) {
			invalid(c, "следующее обновление должно быть в будущем")
			return
		}
		var id uuid.UUID
		err := s.pool.QueryRow(c.Request.Context(), "INSERT INTO support_incidents(bot_id,title,details,keywords,next_update) VALUES($1,$2,$3,$4,$5) RETURNING id", botID(c), v.Title, v.Details, v.Keywords, v.Next).Scan(&id)
		reply(c, gin.H{"id": id}, err)
	})
	g.PUT("/incidents/:id", owner, func(c *gin.Context) {
		var v incidentForm
		if !body(c, &v) {
			return
		}
		id, err := uuid.Parse(c.Param("id"))
		if err != nil || !v.Next.After(time.Now()) {
			invalid(c, "проверьте идентификатор и время")
			return
		}
		err = s.pool.QueryRow(c.Request.Context(), "UPDATE support_incidents SET title=$3,details=$4,keywords=$5,next_update=$6 WHERE bot_id=$1 AND id=$2 AND resolution IS NULL RETURNING id", botID(c), id, v.Title, v.Details, v.Keywords, v.Next).Scan(&id)
		reply(c, gin.H{"id": id}, err)
	})
	g.GET("/incidents", func(c *gin.Context) {
		rows, err := s.pool.Query(c.Request.Context(), "SELECT id::text AS id,title,details,keywords,next_update,resolution FROM support_incidents WHERE bot_id=$1 ORDER BY created_at DESC LIMIT 100", botID(c))
		if err != nil {
			reply(c, nil, err)
			return
		}
		items, err := pgx.CollectRows(rows, pgx.RowToMap)
		reply(c, items, err)
	})
	g.POST("/incidents/:id/resolve", owner, func(c *gin.Context) {
		var v struct {
			Resolution string `json:"resolution" binding:"required,max=1200"`
		}
		if !body(c, &v) {
			return
		}
		id, err := uuid.Parse(c.Param("id"))
		if err != nil {
			invalid(c, "неверный инцидент")
			return
		}
		err = s.tx.Do(c.Request.Context(), func(ctx context.Context) error {
			q := s.q(ctx)
			var title string
			var old *string
			err := q.QueryRow(ctx, "SELECT title,resolution FROM support_incidents WHERE bot_id=$1 AND id=$2 FOR UPDATE", botID(c), id).Scan(&title, &old)
			if err != nil {
				return err
			}
			if old != nil {
				if *old != v.Resolution {
					return httpx.NewError(409, "инцидент уже закрыт")
				}
				return nil
			}
			_, err = q.Exec(ctx, "UPDATE support_incidents SET resolution=$2 WHERE id=$1", id, v.Resolution)
			if err != nil {
				return err
			}
			rows, err := q.Query(ctx, "SELECT cu.tg_user_id FROM support_subscribers s JOIN customers cu ON cu.id=s.customer_id WHERE incident_id=$1", id)
			if err != nil {
				return err
			}
			chats, err := pgx.CollectRows(rows, pgx.RowTo[int64])
			if err != nil {
				return err
			}
			for _, chat := range chats {
				if err := s.notify(ctx, botID(c), chat, "incident", id.String(), "Проблема устранена · "+title+"\n"+v.Resolution, nil); err != nil {
					return err
				}
			}
			return nil
		})
		reply(c, gin.H{"id": id}, err)
	})
}
func (s *Service) incident(ctx context.Context, c kernel.SupportChat, text, cmd string, args []string) (kernel.SupportReply, error) {
	q := s.q(ctx)
	if cmd == "/watch" || cmd == "/unwatch" {
		if len(args) != 1 {
			return say("Выберите инцидент в /incidents."), nil
		}
		id, err := uuid.Parse(args[0])
		if err != nil {
			return say("Неверный инцидент."), nil
		}
		var resolved *string
		err = q.QueryRow(ctx, "SELECT resolution FROM support_incidents WHERE bot_id=$1 AND id=$2 FOR UPDATE", c.BotID, id).Scan(&resolved)
		if errors.Is(err, pgx.ErrNoRows) {
			return say("Инцидент не найден."), nil
		}
		if err != nil {
			return kernel.SupportReply{}, err
		}
		if cmd == "/unwatch" {
			_, err = q.Exec(ctx, "DELETE FROM support_subscribers WHERE incident_id=$1 AND customer_id=$2", id, c.CustomerID)
			return say("Подписка отменена."), err
		}
		if resolved != nil {
			return say("Проблема уже устранена. " + *resolved), nil
		}
		_, err = q.Exec(ctx, "INSERT INTO support_subscribers VALUES($1,$2) ON CONFLICT DO NOTHING", id, c.CustomerID)
		return say("Сообщу в этом чате, когда проблему устранят.", []string{"/unwatch " + id.String()}), err
	}
	rows, err := q.Query(ctx, `SELECT id,title,details,next_update FROM support_incidents WHERE bot_id=$1 AND resolution IS NULL AND
	($2 OR EXISTS(SELECT FROM unnest(keywords) k WHERE strpos(closer_lower($3),closer_lower(trim(k)))>0 AND trim(k)<>''))
	ORDER BY created_at DESC LIMIT 5`, c.BotID, cmd == "/incidents", text)
	if err != nil {
		return kernel.SupportReply{}, err
	}
	defer rows.Close()
	var lines []string
	var buttons [][]string
	for rows.Next() {
		var id uuid.UUID
		var title, details string
		var next time.Time
		if err := rows.Scan(&id, &title, &details, &next); err != nil {
			return kernel.SupportReply{}, err
		}
		lines = append(lines, fmt.Sprintf("%s\n%s\nЗапланированное обновление: %s.", title, details, next.UTC().Format("02.01 15:04 UTC")))
		buttons = append(buttons, []string{"/watch " + id.String()})
	}
	if err := rows.Err(); err != nil {
		return kernel.SupportReply{}, err
	}
	if len(lines) == 0 {
		if cmd == "/incidents" {
			return say("Открытых инцидентов нет."), nil
		}
		return kernel.SupportReply{}, nil
	}
	return say(strings.Join(lines, "\n\n")+"\nЧтобы получить уведомление, нажмите /watch с номером инцидента.", buttons...), nil
}
