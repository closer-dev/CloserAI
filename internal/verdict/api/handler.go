package api

import (
	auth "closerai/internal/auth/api"
	"closerai/internal/platform/httpx"
	"closerai/internal/verdict/domain"
	"errors"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"net/http"
)

func Routes(r gin.IRouter, s domain.Reader) {
	r.GET("/conversations/:id/verdict", func(c *gin.Context) {
		id, err := uuid.Parse(c.Param("id"))
		if err != nil {
			httpx.BadRequest(c, err)
			return
		}
		state, err := s.Get(c.Request.Context(), auth.FromContext(c).TenantID, id)
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.Fail(c, httpx.ErrNotFound)
			return
		}
		if err != nil {
			httpx.Fail(c, err)
			return
		}
		c.JSON(http.StatusOK, state)
	})
}
