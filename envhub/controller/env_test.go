package controller

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"envhub/models"
	"envhub/service"
)

func setupTestRouter(storage service.EnvStorage) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	if storage == nil {
		storage = service.NewFakeEnvStorage()
	}
	ctrl := NewEnvController(storage, nil, nil)
	ctrl.RegisterEnvRoutes(r)
	return r
}

func TestListEnvs_WithVersions(t *testing.T) {
	ctx := context.Background()
	storage := service.NewFakeEnvStorage()
	r := setupTestRouter(storage)

	// 创建 myenv 的 1.0.0 和 2.0.0
	name := "myenv"
	for _, v := range []string{"1.0.0", "2.0.0"} {
		env := models.NewEnv(name+"-"+v, name, "desc", v, "https://git.example.com")
		_ = storage.Create(ctx, name+"-"+v, env, map[string]string{"name": name, "version": v})
	}

	// GET /env 服务端接口：返回全部
	req := httptest.NewRequest(http.MethodGet, "/env", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("GET /env status=%d body=%s", w.Code, w.Body.String())
	}

	var resp struct {
		Success bool `json:"success"`
		Data    []struct {
			Name     string   `json:"name"`
			Version  string   `json:"version"`
			Versions []string `json:"versions"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !resp.Success {
		t.Fatal("success=false")
	}

	var found bool
	for _, item := range resp.Data {
		if item.Name == name {
			found = true
			if item.Version != "2.0.0" {
				t.Errorf("latest version want 2.0.0, got %s", item.Version)
			}
			if len(item.Versions) != 2 {
				t.Errorf("versions want 2, got %d: %v", len(item.Versions), item.Versions)
			}
			if len(item.Versions) >= 2 && item.Versions[0] != "2.0.0" {
				t.Errorf("versions should be desc order, got %v", item.Versions)
			}
			break
		}
	}
	if !found {
		t.Fatalf("env %s not in response: %s", name, w.Body.String())
	}
	t.Logf("GET /env 验证通过: name=%s latest=2.0.0 versions=[2.0.0, 1.0.0]", name)
}
