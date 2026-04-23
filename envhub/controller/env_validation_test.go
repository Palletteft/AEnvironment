package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"envhub/models"

	"github.com/gin-gonic/gin"
)

func TestCreateEnvRejectsInvalidName(t *testing.T) {
	gin.SetMode(gin.TestMode)

	ctrl := NewEnvController(nil, nil, nil, nil)
	router := gin.New()
	router.POST("/env", ctrl.CreateEnv)

	req := httptest.NewRequest(http.MethodPost, "/env", strings.NewReader(`{"name":"坏环境","version":"1.0.0"}`))
	req.Header.Set("Content-Type", "application/json")

	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d; body=%s", http.StatusBadRequest, rec.Code, rec.Body.String())
	}

	var resp models.Response
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if !strings.Contains(resp.Message, "Invalid environment name") {
		t.Fatalf("unexpected error message: %q", resp.Message)
	}
}

func TestBuildEnvWithVersionsItemKeepsInvalidEnvNameForReadCompatibility(t *testing.T) {
	ctrl := NewEnvController(nil, nil, nil, nil)

	item := ctrl.buildEnvWithVersionsItem([]*models.Env{
		models.NewEnv("坏环境-1.0.0", "坏环境", "", "1.0.0", ""),
	})
	if item == nil {
		t.Fatal("expected invalid env name to remain visible in list responses")
	}
	if item.Name != "坏环境" {
		t.Fatalf("unexpected env name: %q", item.Name)
	}
}
