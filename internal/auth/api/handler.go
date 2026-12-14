package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"closerai/internal/auth/app"
	"closerai/internal/auth/domain"
	"closerai/internal/kernel"
	"closerai/internal/platform/httpx"
)

type Config struct {
	ResetLimiter ResetLimiter
	ClientIP     func(*gin.Context) string
	// SecureCookie=true, если панель открывается по HTTPS.
	SecureCookie bool
	SessionTTL   time.Duration
}

type Handler struct {
	svc *app.Service
	cfg Config
}

func NewHandler(svc *app.Service, cfg Config) *Handler { return &Handler{svc: svc, cfg: cfg} }

func (h *Handler) Routes(r *gin.RouterGroup) {
	a := r.Group("/auth")
	a.POST("/register", h.resetIPLimit("register", 10), h.register)
	a.POST("/login", h.resetIPLimit("login", 30), h.login)
	a.POST("/logout", h.logout)
	a.POST("/password/forgot", h.resetIPLimit("forgot", 10), h.forgotPassword)
	a.POST("/password/reset", h.resetIPLimit("reset", 30), h.resetPassword)

	// доступно и до подтверждения email
	s := r.Group("", h.sessionMiddleware())
	s.GET("/me", h.me)
	s.POST("/auth/verify", h.resetIPLimit("verify", 30), h.accountLimit("verify", 10), h.verify)
	s.POST("/auth/resend", h.resetIPLimit("resend", 10), h.accountLimit("resend", 3), h.resend)
	s.POST("/auth/logout-all", h.logoutAll)
	s.POST("/auth/password/change", h.resetIPLimit("password-change", 30), h.accountLimit("password-change", 10), h.changePassword)

	p := r.Group("", h.Middleware())
	p.GET("/users", h.listUsers)
	p.POST("/users", RequireRole(kernel.RoleOwner), h.createUser)
	p.PATCH("/users/:id", RequireRole(kernel.RoleOwner), h.updateUser)
}

// ---------- DTO ----------

type registerRequest struct {
	CompanyName string `json:"company_name" binding:"required,max=200"`
	Name        string `json:"name" binding:"required,max=200"`
	Email       string `json:"email" binding:"required,email,max=254"`
	Password    string `json:"password" binding:"required,min=8,max=72"`
}

type loginRequest struct {
	Email    string `json:"email" binding:"required,email"`
	Password string `json:"password" binding:"required"`
}

type verifyRequest struct {
	Code string `json:"code" binding:"required,len=6,numeric"`
}

type createUserRequest struct {
	Name     string      `json:"name" binding:"required,max=200"`
	Email    string      `json:"email" binding:"required,email,max=254"`
	Password string      `json:"password" binding:"required,min=8,max=72"`
	Role     kernel.Role `json:"role" binding:"required,oneof=owner operator"`
}

type userResponse struct {
	IsActive      bool        `json:"is_active"`
	ID            uuid.UUID   `json:"id"`
	TenantID      uuid.UUID   `json:"tenant_id"`
	Email         string      `json:"email"`
	Name          string      `json:"name"`
	Role          kernel.Role `json:"role"`
	EmailVerified bool        `json:"email_verified"`
	CreatedAt     time.Time   `json:"created_at"`
}

func toResponse(u domain.User) userResponse {
	return userResponse{
		IsActive: u.IsActive,
		ID:       u.ID, TenantID: u.TenantID, Email: u.Email, Name: u.Name, Role: u.Role,
		EmailVerified: u.EmailVerified(), CreatedAt: u.CreatedAt,
	}
}

// ---------- handlers ----------

func (h *Handler) register(c *gin.Context) {
	var in registerRequest
	if err := c.ShouldBindJSON(&in); err != nil {
		httpx.BadRequest(c, err)
		return
	}
	if !h.allowReset(c, "register:email:"+domain.NormalizeEmail(in.Email), 3) {
		return
	}
	u, tok, err := h.svc.Register(c.Request.Context(), app.RegisterCmd(in))
	if err != nil {
		fail(c, err)
		return
	}
	h.setSession(c, tok)
	c.JSON(http.StatusCreated, toResponse(u))
}

func (h *Handler) login(c *gin.Context) {
	var in loginRequest
	if err := c.ShouldBindJSON(&in); err != nil {
		httpx.BadRequest(c, err)
		return
	}
	if !h.allowReset(c, "login:email:"+domain.NormalizeEmail(in.Email), 10) {
		return
	}
	u, tok, err := h.svc.Login(c.Request.Context(), app.LoginCmd(in))
	if err != nil {
		fail(c, err)
		return
	}
	h.setSession(c, tok)
	c.JSON(http.StatusOK, toResponse(u))
}

func (h *Handler) logout(c *gin.Context) {
	h.clearSession(c)
	c.Status(http.StatusNoContent)
}

func (h *Handler) logoutAll(c *gin.Context) {
	if err := h.svc.LogoutAll(c.Request.Context(), FromContext(c)); err != nil {
		fail(c, err)
		return
	}
	h.clearSession(c)
	c.Status(http.StatusNoContent)
}

func (h *Handler) changePassword(c *gin.Context) {
	var in struct {
		CurrentPassword string `json:"current_password" binding:"required,max=72"`
		NewPassword     string `json:"new_password" binding:"required"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		httpx.Fail(c, httpx.NewError(http.StatusBadRequest, "укажите текущий и новый пароль"))
		return
	}
	if err := h.svc.ChangePassword(c.Request.Context(), FromContext(c), app.ChangePasswordCmd{
		CurrentPassword: in.CurrentPassword, NewPassword: in.NewPassword,
	}); err != nil {
		fail(c, err)
		return
	}
	h.clearSession(c)
	c.Status(http.StatusNoContent)
}

func (h *Handler) updateUser(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		httpx.Fail(c, httpx.NewError(http.StatusBadRequest, "некорректный идентификатор сотрудника"))
		return
	}
	var in struct {
		Role     *kernel.Role `json:"role" binding:"omitempty,oneof=owner operator"`
		IsActive *bool        `json:"is_active"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		httpx.BadRequest(c, err)
		return
	}
	u, err := h.svc.UpdateUser(c.Request.Context(), FromContext(c), id, app.UpdateUserCmd{Role: in.Role, IsActive: in.IsActive})
	if err != nil {
		if errors.Is(err, domain.ErrUserNotFound) {
			httpx.Fail(c, httpx.ErrNotFound)
			return
		}
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, toResponse(u))
}

func (h *Handler) verify(c *gin.Context) {
	var in verifyRequest
	if err := c.ShouldBindJSON(&in); err != nil {
		httpx.Fail(c, httpx.NewError(http.StatusBadRequest, "код должен состоять из 6 цифр"))
		return
	}
	u, tok, err := h.svc.VerifyEmail(c.Request.Context(), FromContext(c), in.Code)
	if err != nil {
		fail(c, err)
		return
	}
	h.setSession(c, tok)
	c.JSON(http.StatusOK, toResponse(u))
}

func (h *Handler) resend(c *gin.Context) {
	if err := h.svc.ResendVerifyCode(c.Request.Context(), FromContext(c)); err != nil {
		fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) me(c *gin.Context) {
	u, err := h.svc.Me(c.Request.Context(), FromContext(c))
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, toResponse(u))
}

func (h *Handler) listUsers(c *gin.Context) {
	users, err := h.svc.ListUsers(c.Request.Context(), FromContext(c).TenantID)
	if err != nil {
		fail(c, err)
		return
	}
	out := make([]userResponse, len(users))
	for i, u := range users {
		out[i] = toResponse(u)
	}
	c.JSON(http.StatusOK, out)
}

func (h *Handler) createUser(c *gin.Context) {
	var in createUserRequest
	if err := c.ShouldBindJSON(&in); err != nil {
		httpx.BadRequest(c, err)
		return
	}
	u, err := h.svc.CreateUser(c.Request.Context(), FromContext(c).TenantID, app.CreateUserCmd(in))
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusCreated, toResponse(u))
}
