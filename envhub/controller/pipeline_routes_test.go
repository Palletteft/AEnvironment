package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestPipelineRoutesArePublic(t *testing.T) {
	gin.SetMode(gin.TestMode)

	ctrl := NewEnvController(nil, nil, nil, nil)
	router := gin.New()
	ctrl.RegisterEnvRoutes(router)

	tests := []struct {
		name string
		path string
	}{
		{
			name: "tree route bypasses auth middleware",
			path: "/pipeline/tree",
		},
		{
			name: "file route bypasses auth middleware",
			path: "/pipeline/file",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			rec := httptest.NewRecorder()

			router.ServeHTTP(rec, req)

			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("expected %d, got %d; body=%s", http.StatusServiceUnavailable, rec.Code, rec.Body.String())
			}
		})
	}
}
