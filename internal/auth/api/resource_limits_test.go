package api_test

import (
	"net/http/httptest"
	"strings"
	"testing"

	"closerai/internal/auth/api"
	"closerai/internal/auth/app"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestLoginLimitNormalizesAccount(t *testing.T) {
	gin.SetMode(gin.TestMode)
	limiter := &resetLimits{counts: map[string]int{app.ResetTokenHash("login:email:person@example.com"): 10}}
	r := gin.New()
	require.NoError(t, r.SetTrustedProxies(nil))
	api.NewHandler(&app.Service{}, api.Config{ResetLimiter: limiter}).Routes(r.Group("/api"))
	req := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(`{"email":"PERSON@Example.com","password":"password"}`))
	req.RemoteAddr = "192.0.2.1:123"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	require.Equal(t, 429, rec.Code)
	require.Equal(t, "2", rec.Header().Get("Retry-After"))
}

func TestLoginIPLimitTrustedProxies(t *testing.T) {
	for _, trusted := range []bool{false, true} {
		t.Run(map[bool]string{false: "untrusted", true: "trusted"}[trusted], func(t *testing.T) {
			limiter := &resetLimits{counts: map[string]int{}}
			r := gin.New()
			var proxies []string
			if trusted {
				proxies = []string{"192.0.2.1"}
			}
			require.NoError(t, r.SetTrustedProxies(proxies))
			api.NewHandler(&app.Service{}, api.Config{ResetLimiter: limiter, ClientIP: func(c *gin.Context) string { return c.ClientIP() }}).Routes(r.Group("/api"))
			request := func(forward string) int {
				req := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(`{`))
				req.RemoteAddr = "192.0.2.1:123"
				req.Header.Set("X-Forwarded-For", forward)
				rec := httptest.NewRecorder()
				r.ServeHTTP(rec, req)
				return rec.Code
			}
			for i := 0; i < 30; i++ {
				require.Equal(t, 400, request("198.51.100.1"))
			}
			if trusted {
				require.Equal(t, 400, request("198.51.100.2"))
			} else {
				require.Equal(t, 429, request("198.51.100.2"))
			}
		})
	}
}
