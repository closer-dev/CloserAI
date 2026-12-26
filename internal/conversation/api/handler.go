package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	auth "closerai/internal/auth/api"
	"closerai/internal/conversation/app"
	"closerai/internal/conversation/domain"
	"closerai/internal/kernel"
	"closerai/internal/kernel/channel"
	"closerai/internal/platform/httpx"
)

func Routes(r gin.IRouter, service *app.Service) {
	r.GET("/conversations", func(c *gin.Context) {
		var query struct {
			Status   kernel.ConversationStatus `form:"status" binding:"omitempty,oneof=bot waiting_operator operator closed"`
			BotID    string                    `form:"bot_id"`
			Search   string                    `form:"q" binding:"max=200"`
			Page     int32                     `form:"page" binding:"omitempty,min=1,max=100000"`
			PageSize int32                     `form:"page_size" binding:"omitempty,min=1,max=100"`
		}
		if err := c.ShouldBindQuery(&query); err != nil {
			httpx.BadRequest(c, err)
			return
		}
		var bot uuid.NullUUID
		if query.BotID != "" {
			id, err := uuid.Parse(query.BotID)
			if err != nil {
				httpx.BadRequest(c, err)
				return
			}
			bot = uuid.NullUUID{UUID: id, Valid: true}
		}
		page, size := max(1, query.Page), query.PageSize
		if size == 0 {
			size = 25
		}
		items, err := service.List(c.Request.Context(), auth.FromContext(c).TenantID, domain.Filter{
			Status: query.Status, BotID: bot, Query: strings.TrimSpace(query.Search), Offset: (page - 1) * size, Limit: size + 1,
		})
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"items": items[:min(int(size), len(items))], "page": page, "page_size": size, "has_more": len(items) > int(size)})
	})
	r.GET("/conversations/summary", func(c *gin.Context) {
		var bot uuid.NullUUID
		if raw := c.Query("bot_id"); raw != "" {
			id, err := uuid.Parse(raw)
			if err != nil {
				httpx.BadRequest(c, err)
				return
			}
			bot = uuid.NullUUID{UUID: id, Valid: true}
		}
		counts, err := service.Counts(c.Request.Context(), auth.FromContext(c).TenantID, bot)
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(http.StatusOK, counts)
	})
	r.GET("/conversations/:id", withID(func(c *gin.Context, id uuid.UUID) {
		var query struct {
			Before int64 `form:"before" binding:"min=0"`
		}
		if err := c.ShouldBindQuery(&query); err != nil {
			httpx.BadRequest(c, err)
			return
		}
		conv, messages, err := service.Detail(c.Request.Context(), auth.FromContext(c).TenantID, id, query.Before)
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"conversation": conv, "messages": messages})
	}))
	actions := map[string]func(context.Context, kernel.Identity, uuid.UUID) error{
		"take": service.Take, "release": service.Release, "close": service.Close,
	}
	for name, action := range actions {
		r.POST("/conversations/:id/"+name, withID(func(c *gin.Context, id uuid.UUID) {
			if err := action(c.Request.Context(), auth.FromContext(c), id); err != nil {
				fail(c, err)
				return
			}
			c.Status(http.StatusNoContent)
		}))
	}
	r.POST("/conversations/:id/messages", withID(func(c *gin.Context, id uuid.UUID) {
		var body struct {
			Text     string `json:"text" binding:"required"`
			Expected int64  `json:"expected_message" binding:"min=0"`
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 128<<10)
		if err := c.ShouldBindJSON(&body); err != nil {
			httpx.BadRequest(c, err)
			return
		}
		messages, err := service.SendChecked(c.Request.Context(), auth.FromContext(c), id, body.Text, body.Expected)
		if err != nil {
			if len(messages) > 0 {
				c.JSON(http.StatusBadGateway, gin.H{"error": "отправлена только часть сообщения", "messages": messages})
				return
			}
			fail(c, err)
			return
		}
		c.JSON(http.StatusCreated, gin.H{"messages": messages})
	}))
}

func withID(handler func(*gin.Context, uuid.UUID)) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := uuid.Parse(c.Param("id"))
		if err != nil {
			httpx.BadRequest(c, err)
			return
		}
		handler(c, id)
	}
}

func fail(c *gin.Context, err error) {
	var rate *channel.RateLimit
	switch {
	case errors.Is(err, domain.ErrNotFound):
		err = httpx.ErrNotFound
	case errors.Is(err, domain.ErrConflict):
		err = httpx.NewError(http.StatusConflict, err.Error())
	case errors.Is(err, domain.ErrForbidden):
		err = httpx.NewError(http.StatusForbidden, err.Error())
	case errors.Is(err, domain.ErrInvalidText):
		err = httpx.NewError(http.StatusBadRequest, err.Error())
	case errors.Is(err, domain.ErrTranslation):
		err = httpx.NewError(http.StatusServiceUnavailable, domain.ErrTranslation.Error())
	case errors.Is(err, domain.ErrChatUnavailable):
		err = httpx.NewError(http.StatusBadGateway, "Telegram не разрешает отправку в этот чат")
	case errors.As(err, &rate):
		c.Header("Retry-After", strconv.Itoa(int(rate.After.Seconds())))
		err = httpx.NewError(http.StatusTooManyRequests, "попробуйте отправить сообщение чуть позже")
	}
	httpx.Fail(c, err)
}
