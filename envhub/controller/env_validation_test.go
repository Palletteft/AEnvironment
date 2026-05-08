package controller

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"envhub/models"
	envservice "envhub/service"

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

type frontendListStub struct {
	stubEnvStorage
	names []string
	envs  []*models.Env
	total int64
}

func (s *frontendListStub) ListNamesPaginated(ctx context.Context, labels map[string]string, cursor string, limit int) ([]string, bool, error) {
	return s.names, false, nil
}

func (s *frontendListStub) ListByNames(ctx context.Context, names []string) ([]*models.Env, error) {
	return s.envs, nil
}

func (s *frontendListStub) CountDistinctNames(ctx context.Context, labels map[string]string) (int64, error) {
	return s.total, nil
}

func TestListEnvsPagedHidesDeletedVersions(t *testing.T) {
	gin.SetMode(gin.TestMode)

	active := models.NewEnv("demo-1.0.0", "demo", "", "1.0.0", "")
	active.Status = models.EnvStatusReady
	deleted := models.NewEnv("demo-2.0.0", "demo", "", "2.0.0", "")
	deleted.Status = models.EnvStatusDeleted

	ctrl := NewEnvController(&frontendListStub{
		names: []string{"demo"},
		envs:  []*models.Env{deleted, active},
		total: 1,
	}, nil, nil, nil)
	router := gin.New()
	router.GET("/env/list", ctrl.ListEnvsPaged)

	req := httptest.NewRequest(http.MethodGet, "/env/list", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d; body=%s", http.StatusOK, rec.Code, rec.Body.String())
	}

	var resp struct {
		Success bool `json:"success"`
		Data    struct {
			Items []struct {
				Name     string   `json:"name"`
				Version  string   `json:"version"`
				Versions []string `json:"versions"`
			} `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if !resp.Success {
		t.Fatalf("expected success response: %s", rec.Body.String())
	}
	if len(resp.Data.Items) != 1 {
		t.Fatalf("expected one visible item, got %d: %s", len(resp.Data.Items), rec.Body.String())
	}
	item := resp.Data.Items[0]
	if item.Name != "demo" || item.Version != "1.0.0" {
		t.Fatalf("deleted latest version should be hidden, got %s@%s", item.Name, item.Version)
	}
	if len(item.Versions) != 1 || item.Versions[0] != "1.0.0" {
		t.Fatalf("deleted version should not appear in versions: %v", item.Versions)
	}
}

type adminMarkerStub struct {
	stubEnvStorage
	called      bool
	dryRun      bool
	sampleLimit int
}

func (s *adminMarkerStub) MarkInvalidEnvNamesDeleted(ctx context.Context, dryRun bool, sampleLimit int) (*envservice.MarkInvalidEnvNamesDeletedResult, error) {
	s.called = true
	s.dryRun = dryRun
	s.sampleLimit = sampleLimit
	return &envservice.MarkInvalidEnvNamesDeletedResult{
		DryRun:       dryRun,
		MatchedNames: 1,
		MatchedRows:  2,
		Samples: []envservice.InvalidEnvNameRecord{
			{ID: 101, Name: "Bad/Name", Version: "1.0.0", Status: "Ready"},
		},
	}, nil
}

func TestMarkInvalidEnvNamesDeletedRequiresAdminKey(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("AENV_ADMIN_API_KEY", "secret")

	storage := &adminMarkerStub{}
	ctrl := NewEnvController(storage, nil, nil, nil)
	router := gin.New()
	router.POST("/admin/env/mark-invalid-names-deleted", ctrl.MarkInvalidEnvNamesDeleted)

	req := httptest.NewRequest(http.MethodPost, "/admin/env/mark-invalid-names-deleted", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Admin-Key", "wrong")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected status %d, got %d; body=%s", http.StatusUnauthorized, rec.Code, rec.Body.String())
	}
	if storage.called {
		t.Fatal("admin operation should not be called with invalid key")
	}
}

func TestMarkInvalidEnvNamesDeletedDefaultsToDryRun(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("AENV_ADMIN_API_KEY", "secret")

	storage := &adminMarkerStub{}
	ctrl := NewEnvController(storage, nil, nil, nil)
	router := gin.New()
	router.POST("/admin/env/mark-invalid-names-deleted", ctrl.MarkInvalidEnvNamesDeleted)

	req := httptest.NewRequest(http.MethodPost, "/admin/env/mark-invalid-names-deleted", strings.NewReader(`{"sampleLimit":5}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Admin-Key", "secret")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d; body=%s", http.StatusOK, rec.Code, rec.Body.String())
	}
	if !storage.called {
		t.Fatal("expected admin operation to be called")
	}
	if !storage.dryRun {
		t.Fatal("expected dryRun to default to true")
	}
	if storage.sampleLimit != 5 {
		t.Fatalf("unexpected sampleLimit: %d", storage.sampleLimit)
	}
}
