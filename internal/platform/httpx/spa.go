// Package httpx — общие HTTP-хелперы для Gin.
package httpx

import (
	"io/fs"
	"net/http"
	"path"
	"strings"

	"github.com/gin-gonic/gin"
)

// Frontend serves the HTML, assets and navigation payloads from the Next.js export.
func Frontend(fsys fs.FS) gin.HandlerFunc {
	fileServer := http.FileServer(http.FS(fsys))
	return func(c *gin.Context) {
		p := c.Request.URL.Path
		if p == "/api" || p == "/tg" || strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, "/tg/") {
			c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
			return
		}
		if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
			c.Status(http.StatusNotFound)
			return
		}
		name := strings.Trim(p, "/")
		if name != "" {
			if file, err := fs.Stat(fsys, name); err == nil && !file.IsDir() {
				fileServer.ServeHTTP(c.Writer, c.Request)
				return
			}
		}
		if html, err := fs.ReadFile(fsys, path.Join(name, "index.html")); err == nil {
			c.Data(http.StatusOK, "text/html; charset=utf-8", html)
			return
		}
		if html, err := fs.ReadFile(fsys, "404.html"); err == nil {
			c.Data(http.StatusNotFound, "text/html; charset=utf-8", html)
			return
		}
		c.Status(http.StatusNotFound)
	}
}
