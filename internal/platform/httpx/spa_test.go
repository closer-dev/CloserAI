package httpx

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestFrontendExport(t *testing.T) {
	router := gin.New()
	router.NoRoute(Frontend(fstest.MapFS{
		"index.html":              {Data: []byte("home")},
		"knowledge/index.html":    {Data: []byte("knowledge")},
		"knowledge/index.txt":     {Data: []byte("route payload")},
		"_next/static/example.js": {Data: []byte("app()")},
		"404.html":                {Data: []byte("missing")},
	}))

	cases := []struct {
		path string
		code int
		body string
	}{
		{"/", http.StatusOK, "home"},
		{"/knowledge/", http.StatusOK, "knowledge"},
		{"/knowledge", http.StatusOK, "knowledge"},
		{"/knowledge/index.txt", http.StatusOK, "route payload"},
		{"/_next/static/example.js", http.StatusOK, "app()"},
		{"/_next/static/absent.js", http.StatusNotFound, "missing"},
		{"/api/no-route", http.StatusNotFound, `{"error":"not found"}`},
		{"/tg/no-route", http.StatusNotFound, `{"error":"not found"}`},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tc.path, nil))
			require.Equal(t, tc.code, w.Code)
			require.Equal(t, tc.body, w.Body.String())
		})
	}
}
