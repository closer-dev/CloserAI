package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	auth "closerai/internal/auth/api"
	"closerai/internal/kernel"
	"closerai/internal/knowledge/domain"
	"closerai/internal/knowledge/infra/parser"
	"closerai/internal/platform/httpx"
)

type Service interface {
	Upload(context.Context, uuid.UUID, string, string, []byte) (domain.Document, error)
	List(context.Context, uuid.UUID) ([]domain.Document, error)
	Delete(context.Context, uuid.UUID, uuid.UUID) error
	Retry(context.Context, uuid.UUID, uuid.UUID) error
	SetPublication(context.Context, uuid.UUID, uuid.UUID, bool) error
}

func Routes(r gin.IRouter, service Service) {
	r.GET("/documents", func(c *gin.Context) {
		docs, err := service.List(c.Request.Context(), auth.FromContext(c).TenantID)
		if err != nil {
			httpx.Fail(c, err)
			return
		}
		c.JSON(http.StatusOK, docs)
	})
	owner := auth.RequireRole(kernel.RoleOwner)
	r.POST("/documents", owner, func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, parser.MaxFileBytes+(64<<10))
		defer func() {
			if form := c.Request.MultipartForm; form != nil {
				_ = form.RemoveAll()
			}
		}()
		file, header, err := c.Request.FormFile("file")
		if err != nil {
			var limit *http.MaxBytesError
			if errors.As(err, &limit) {
				httpx.Fail(c, httpx.NewError(http.StatusRequestEntityTooLarge, "максимальный размер файла — 10 МБ"))
				return
			}
			httpx.BadRequest(c, errors.New("прикрепите файл в поле file"))
			return
		}
		defer file.Close()
		filename := filepath.Base(header.Filename)
		switch strings.ToLower(filepath.Ext(filename)) {
		case ".pdf", ".txt", ".md", ".docx":
		default:
			httpx.Fail(c, httpx.NewError(http.StatusUnsupportedMediaType, "загрузите PDF, TXT, MD или DOCX"))
			return
		}
		if header.Size > parser.MaxFileBytes {
			httpx.Fail(c, httpx.NewError(http.StatusRequestEntityTooLarge, "максимальный размер файла — 10 МБ"))
			return
		}
		data, err := io.ReadAll(io.LimitReader(file, parser.MaxFileBytes+1))
		title := strings.TrimSpace(c.Request.FormValue("title"))
		if title == "" {
			title = filename
		}
		if err != nil || len(data) == 0 || strings.ContainsRune(title+filename, 0) || !utf8.ValidString(title+filename) || utf8.RuneCountInString(title) > 500 {
			httpx.BadRequest(c, errors.New("нужны непустой файл и название до 500 символов"))
			return
		}
		doc, err := service.Upload(c.Request.Context(), auth.FromContext(c).TenantID, title, filename, data)
		if err != nil {
			httpx.Fail(c, err)
			return
		}
		c.JSON(http.StatusAccepted, doc)
	})
	r.POST("/documents/:id/retry", owner, func(c *gin.Context) {
		id, err := uuid.Parse(c.Param("id"))
		if err != nil {
			httpx.BadRequest(c, err)
			return
		}
		err = service.Retry(c.Request.Context(), auth.FromContext(c).TenantID, id)
		if errors.Is(err, domain.ErrIndexRetry) {
			err = httpx.NewError(http.StatusConflict, err.Error())
		}
		if err != nil {
			httpx.Fail(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	})

	r.PATCH("/documents/:id/publication", owner, func(c *gin.Context) {
		id, err := uuid.Parse(c.Param("id"))
		if err != nil {
			httpx.BadRequest(c, err)
			return
		}
		var request struct {
			Published *bool `json:"published" binding:"required"`
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1024)
		if err := c.ShouldBindJSON(&request); err != nil {
			httpx.BadRequest(c, err)
			return
		}
		err = service.SetPublication(c.Request.Context(), auth.FromContext(c).TenantID, id, *request.Published)
		if errors.Is(err, domain.ErrNotFound) {
			err = httpx.ErrNotFound
		}
		if err != nil {
			httpx.Fail(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	})

	r.DELETE("/documents/:id", owner, func(c *gin.Context) {
		id, err := uuid.Parse(c.Param("id"))
		if err != nil {
			httpx.BadRequest(c, err)
			return
		}
		err = service.Delete(c.Request.Context(), auth.FromContext(c).TenantID, id)
		if errors.Is(err, domain.ErrNotFound) {
			err = httpx.ErrNotFound
		}
		if err != nil {
			httpx.Fail(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	})
}
