package support

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
	_ "time/tzdata"

	"closerai/internal/kernel"
	"closerai/internal/platform/httpx"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var codePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

func (s *Service) Routes(r gin.IRouter, identity func(*gin.Context) kernel.Identity, owner gin.HandlerFunc) {
	g := r.Group("/support/:bot", func(c *gin.Context) {
		b, err := uuid.Parse(c.Param("bot"))
		if err != nil {
			httpx.BadRequest(c, err)
			return
		}
		var exists bool
		err = s.pool.QueryRow(c.Request.Context(), "SELECT EXISTS(SELECT FROM bots WHERE tenant_id=$1 AND id=$2)", identity(c).TenantID, b).Scan(&exists)
		if err != nil {
			httpx.Fail(c, err)
			return
		}
		if !exists {
			httpx.Fail(c, httpx.ErrNotFound)
			return
		}
		c.Set("support_bot", b)
		c.Next()
	})

	s.operationsRoutes(g, identity, owner)
	s.workspaceRoutes(g, identity, owner)
	s.ticketRoutes(g, identity)
	s.automationRoutes(g, owner)
	s.flowRoutes(g, owner, identity)
	s.toolRoutes(g, identity, owner)
	s.deskRoutes(g, identity, owner)
	s.qualityRoutes(g, identity, owner)
	s.reportRoutes(g, identity, owner)
	s.policyRoutes(g, owner)
	s.scopeRoutes(g, owner)
	g.POST("/drafts/:id/review", owner, func(c *gin.Context) {
		var v struct {
			Check uuid.UUID `json:"check"`
			Run   uuid.UUID `json:"run_id"`
		}
		id, err := uuid.Parse(c.Param("id"))
		if err != nil {
			invalid(c, "неверная версия")
			return
		}
		if !body(c, &v) {
			return
		}
		reply(c, gin.H{"reviewed": true}, s.review(c.Request.Context(), botID(c), id, v.Check, v.Run, identity(c).UserID))
	})
	s.incidentRoutes(g, owner)
	s.branchRoutes(g, owner)
	s.guideRoutes(g, owner)
	g.GET("/calendars", func(c *gin.Context) { items, err := s.calendars(c.Request.Context(), botID(c)); reply(c, items, err) })
	g.PUT("/calendars/:code", owner, s.putCalendar)
	g.PUT("/calendars/:code/slots", owner, s.putSlot)
	g.GET("/calendars/:code/slots", s.listSlots)
}
func botID(c *gin.Context) uuid.UUID { return c.MustGet("support_bot").(uuid.UUID) }
func reply(c *gin.Context, obj any, err error) {
	if errors.Is(err, pgx.ErrNoRows) {
		err = httpx.ErrNotFound
	}
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, obj)
}
func body(c *gin.Context, dst any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 128<<10)
	if err := c.ShouldBindJSON(dst); err != nil {
		httpx.BadRequest(c, err)
		return false
	}
	return true
}
func invalid(c *gin.Context, msg string) { httpx.BadRequest(c, errors.New(msg)) }
func (s *Service) putCalendar(c *gin.Context) {
	var v struct {
		Title string `json:"title" binding:"required,max=120"`
		Zone  string `json:"zone" binding:"required,max=80"`
	}
	if !body(c, &v) {
		return
	}
	code := c.Param("code")
	if _, err := time.LoadLocation(v.Zone); err != nil || v.Zone == "Local" || !codePattern.MatchString(code) || strings.TrimSpace(v.Title) == "" {
		invalid(c, "нужны код расписания, название и часовой пояс IANA")
		return
	}
	// Once slots exist their advertised time zone is part of the contract.
	var id uuid.UUID
	err := s.pool.QueryRow(c.Request.Context(), `INSERT INTO support_calendars(bot_id,code,title,zone) VALUES($1,$2,$3,$4)
	ON CONFLICT(bot_id,code) DO UPDATE SET title=excluded.title WHERE support_calendars.zone=excluded.zone RETURNING id`, botID(c), code, v.Title, v.Zone).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = httpx.NewError(409, "для другого часового пояса создайте отдельное расписание")
	}
	reply(c, gin.H{"id": id}, err)
}
func (s *Service) putSlot(c *gin.Context) {
	var v struct {
		Starts    time.Time `json:"starts_at" binding:"required"`
		Available *bool     `json:"available" binding:"required"`
	}
	if !body(c, &v) {
		return
	}
	if !v.Starts.After(time.Now()) || v.Starts.Second() != 0 || v.Starts.Nanosecond() != 0 {
		invalid(c, "укажите будущее время с точностью до минуты и часовым поясом")
		return
	}
	var slot uuid.UUID
	err := s.tx.Do(c.Request.Context(), func(ctx context.Context) error {
		q := s.q(ctx)
		var cal uuid.UUID
		err := q.QueryRow(ctx, "SELECT id FROM support_calendars WHERE bot_id=$1 AND code=$2 FOR UPDATE", botID(c), c.Param("code")).Scan(&cal)
		if err != nil {
			return err
		}
		err = q.QueryRow(ctx, `INSERT INTO support_slots(calendar_id,starts_at,available) VALUES($1,$2,$3)
		ON CONFLICT(calendar_id,starts_at) DO UPDATE SET available=excluded.available
		WHERE excluded.available OR NOT EXISTS(SELECT FROM support_offers o WHERE o.slot_id=support_slots.id AND o.state='booked') RETURNING id`, cal, v.Starts, *v.Available).Scan(&slot)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NewError(409, "окно занято подтверждённой записью")
		}
		if err != nil {
			return err
		}
		if !*v.Available {
			_, err = q.Exec(ctx, "UPDATE support_offers SET state='expired' WHERE slot_id=$1 AND state='offered'", slot)
			if err != nil {
				return err
			}
		}
		return s.matchSlots(ctx, cal)
	})
	reply(c, gin.H{"id": slot}, err)
}
func (s *Service) listSlots(c *gin.Context) {
	rows, err := s.pool.Query(c.Request.Context(), `SELECT t.id::text AS id,t.starts_at,t.available,coalesce(o.state,'') AS state,cu.id::text AS customer_id
	FROM support_calendars cal JOIN support_slots t ON t.calendar_id=cal.id
	LEFT JOIN support_offers o ON o.slot_id=t.id AND (o.state='booked' OR (o.state='offered' AND o.expires_at>now()))
	LEFT JOIN support_waiters w ON w.id=o.waiter_id LEFT JOIN customers cu ON cu.id=w.customer_id
	WHERE cal.bot_id=$1 AND cal.code=$2 AND t.starts_at>now() ORDER BY t.starts_at LIMIT 500`, botID(c), c.Param("code"))
	if err != nil {
		httpx.Fail(c, err)
		return
	}
	items, err := pgx.CollectRows(rows, pgx.RowToMap)
	reply(c, items, err)
}
