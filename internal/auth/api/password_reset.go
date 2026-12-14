package api

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"

	"closerai/internal/auth/app"
	"closerai/internal/auth/domain"
	"closerai/internal/platform/httpx"
)

type ResetLimiter interface {
	Allow(ctx context.Context, key string, limit int, window time.Duration) (time.Duration, error)
}

func (h *Handler) allowReset(c *gin.Context, key string, limit int) bool {
	if h.cfg.ResetLimiter == nil {
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return false
	}
	wait, err := h.cfg.ResetLimiter.Allow(c.Request.Context(), app.ResetTokenHash(key), limit, 15*time.Minute)
	if err != nil {
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return false
	}
	if wait > 0 {
		c.Header("Retry-After", fmt.Sprint(int(math.Ceil(wait.Seconds()))))
		httpx.Fail(c, httpx.NewError(http.StatusTooManyRequests, "слишком много запросов, попробуйте позже"))
		c.Abort()
		return false
	}
	return true
}

func (h *Handler) resetIPLimit(route string, limit int) gin.HandlerFunc {
	return func(c *gin.Context) {
		// Use the socket peer. Forwarded headers are untrusted; deployment must
		// configure explicit trusted proxies before enabling forwarded client IPs.
		ip, _, err := net.SplitHostPort(c.Request.RemoteAddr)
		if err != nil {
			ip = c.Request.RemoteAddr
		}
		if parsed := net.ParseIP(ip); parsed != nil {
			ip = parsed.String()
		}
		if h.cfg.ClientIP != nil {
			ip = h.cfg.ClientIP(c)
		}
		if !h.allowReset(c, route+":ip:"+ip, limit) {
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4<<10)
		c.Next()
	}
}

func (h *Handler) forgotPassword(c *gin.Context) {
	var in struct {
		Email string `json:"email" binding:"required,max=254"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		httpx.Fail(c, httpx.NewError(http.StatusBadRequest, "укажите email"))
		return
	}
	in.Email = domain.NormalizeEmail(in.Email)
	if err := binding.Validator.ValidateStruct(struct {
		Email string `binding:"required,email,max=254"`
	}{in.Email}); err != nil {
		httpx.Fail(c, httpx.NewError(http.StatusBadRequest, "укажите корректный email"))
		return
	}
	if !h.allowReset(c, "forgot:email:"+in.Email, 3) {
		return
	}
	if err := h.svc.ForgotPassword(c.Request.Context(), in.Email); err != nil {
		// Even issuance/delivery failures must not expose address existence.
		slog.ErrorContext(c.Request.Context(), "password reset request failed")
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) resetPassword(c *gin.Context) {
	var in struct {
		Token       string `json:"token" binding:"required,len=43"`
		NewPassword string `json:"new_password" binding:"required"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		httpx.Fail(c, httpx.NewError(http.StatusBadRequest, "укажите токен восстановления и новый пароль"))
		return
	}
	if !h.allowReset(c, "reset:token:"+in.Token, 5) {
		return
	}
	if err := h.svc.ResetPassword(c.Request.Context(), in.Token, in.NewPassword); err != nil {
		fail(c, err)
		return
	}
	h.clearSession(c)
	c.Status(http.StatusNoContent)
}

func (h *Handler) accountLimit(route string, limit int) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !h.allowReset(c, route+":account:"+FromContext(c).UserID.String(), limit) {
			return
		}
		c.Next()
	}
}
