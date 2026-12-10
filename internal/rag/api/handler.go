package api

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	auth "closerai/internal/auth/api"
	"closerai/internal/kernel"
	"closerai/internal/platform/httpx"
	"closerai/internal/rag/domain"
)

func Routes(r gin.IRouter, service domain.Service, settings func(*gin.Context, uuid.UUID) (string, float64, error)) {
	r.POST("/rag/test", auth.RequireRole(kernel.RoleOwner), func(c *gin.Context) {
		var body struct {
			BotID    uuid.UUID     `json:"bot_id"`
			Question string        `json:"question" binding:"required"`
			History  []domain.Turn `json:"history" binding:"max=3,dive"`
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
		if err := c.ShouldBindJSON(&body); err != nil {
			httpx.BadRequest(c, err)
			return
		}
		prompt, threshold, err := settings(c, body.BotID)
		if err != nil {
			httpx.Fail(c, err)
			return
		}
		result, err := service.Answer(c.Request.Context(), domain.Request{
			TenantID: auth.FromContext(c).TenantID, SystemPrompt: prompt, Threshold: threshold,
			Question: body.Question, History: body.History,
		})
		if errors.Is(err, domain.ErrInvalidQuestion) {
			httpx.BadRequest(c, err)
			return
		}
		if err != nil {
			httpx.Fail(c, err)
			return
		}
		c.JSON(http.StatusOK, result)
	})
}
