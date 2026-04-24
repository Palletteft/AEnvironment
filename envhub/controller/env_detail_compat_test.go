package controller

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"envhub/models"
	envservice "envhub/service"

	"github.com/gin-gonic/gin"
)

type stubEnvStorage struct {
	envsByKey      map[string]*models.Env
	versionsByName map[string][]string
}

func (s *stubEnvStorage) Get(ctx context.Context, key string) (*models.Env, int64, error) {
	if env, ok := s.envsByKey[key]; ok {
		return env, 1, nil
	}
	return nil, 0, errEnvLookupNotFound
}

func (s *stubEnvStorage) Create(ctx context.Context, key string, env *models.Env, labels map[string]string) error {
	return nil
}

func (s *stubEnvStorage) Update(ctx context.Context, key string, env *models.Env, resourceVersion int64, labels map[string]string) error {
	return nil
}

func (s *stubEnvStorage) Delete(ctx context.Context, key string) error {
	return nil
}

func (s *stubEnvStorage) List(ctx context.Context, labels map[string]string) ([]string, error) {
	return nil, nil
}

func (s *stubEnvStorage) ListAll(ctx context.Context, labels map[string]string) ([]*models.Env, error) {
	return nil, nil
}

func (s *stubEnvStorage) ListAllChunked(ctx context.Context, labels map[string]string, batchSize int, fn func([]*models.Env) error) error {
	return nil
}

func (s *stubEnvStorage) ListNamesPaginated(ctx context.Context, labels map[string]string, cursor string, limit int) ([]string, bool, error) {
	return nil, false, nil
}

func (s *stubEnvStorage) ListByNames(ctx context.Context, names []string) ([]*models.Env, error) {
	return nil, nil
}

func (s *stubEnvStorage) SearchNamesPaginated(ctx context.Context, nameKeyword, tag, cursor string, limit int) ([]string, bool, error) {
	return nil, false, nil
}

func (s *stubEnvStorage) CountDistinctNames(ctx context.Context, labels map[string]string) (int64, error) {
	return 0, nil
}

func (s *stubEnvStorage) CountSearchNames(ctx context.Context, nameKeyword, tag string) (int64, error) {
	return 0, nil
}

func (s *stubEnvStorage) ListVersionsByName(ctx context.Context, name string) ([]string, error) {
	return s.versionsByName[name], nil
}

func (s *stubEnvStorage) Watch(ctx context.Context, rv int64, key string, labels map[string]string) (envservice.WatchClient, error) {
	return nil, nil
}

func TestGetEnvDetailCompatSupportsSpecialCharacterNames(t *testing.T) {
	gin.SetMode(gin.TestMode)

	name := "bad/name%?# env"
	env := models.NewEnv(name+"-1.0.0", name, "legacy", "1.0.0", "")
	storage := &stubEnvStorage{
		envsByKey: map[string]*models.Env{
			name + "-1.0.0": env,
		},
		versionsByName: map[string][]string{
			name: {"1.0.0"},
		},
	}
	ctrl := NewEnvController(storage, nil, nil, nil)
	router := gin.New()
	ctrl.RegisterEnvRoutes(router)

	req := httptest.NewRequest(http.MethodGet, "/env-detail?name="+url.QueryEscape(name)+"&version=1.0.0", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d; body=%s", http.StatusOK, rec.Code, rec.Body.String())
	}

	var resp struct {
		Success bool `json:"success"`
		Data    struct {
			Name     string   `json:"name"`
			Version  string   `json:"version"`
			Versions []string `json:"versions"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if !resp.Success {
		t.Fatalf("expected success response: %s", rec.Body.String())
	}
	if resp.Data.Name != name {
		t.Fatalf("unexpected env name: %q", resp.Data.Name)
	}
	if len(resp.Data.Versions) != 1 || resp.Data.Versions[0] != "1.0.0" {
		t.Fatalf("unexpected versions: %v", resp.Data.Versions)
	}
}

func TestGetEnvDetailCompatUsesLatestVersionWhenVersionMissing(t *testing.T) {
	gin.SetMode(gin.TestMode)

	name := "bad/name%?# env"
	envV1 := models.NewEnv(name+"-1.0.0", name, "legacy", "1.0.0", "")
	envV2 := models.NewEnv(name+"-2.0.0", name, "legacy", "2.0.0", "")
	storage := &stubEnvStorage{
		envsByKey: map[string]*models.Env{
			name + "-1.0.0": envV1,
			name + "-2.0.0": envV2,
		},
		versionsByName: map[string][]string{
			name: {"1.0.0", "2.0.0"},
		},
	}
	ctrl := NewEnvController(storage, nil, nil, nil)
	router := gin.New()
	ctrl.RegisterEnvRoutes(router)

	req := httptest.NewRequest(http.MethodGet, "/env-detail?name="+url.QueryEscape(name), nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d; body=%s", http.StatusOK, rec.Code, rec.Body.String())
	}

	var resp struct {
		Success bool `json:"success"`
		Data    struct {
			Name     string   `json:"name"`
			Version  string   `json:"version"`
			Versions []string `json:"versions"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if !resp.Success {
		t.Fatalf("expected success response: %s", rec.Body.String())
	}
	if resp.Data.Version != "2.0.0" {
		t.Fatalf("unexpected latest version: %q", resp.Data.Version)
	}
	if len(resp.Data.Versions) != 2 || resp.Data.Versions[0] != "2.0.0" {
		t.Fatalf("unexpected versions: %v", resp.Data.Versions)
	}
}

func TestGetEnvDetailCompatUsesLatestVersionWhenVersionIsLiteralLatest(t *testing.T) {
	gin.SetMode(gin.TestMode)

	name := "bn-fit-modify"
	envV1 := models.NewEnv(name+"-1.0.0", name, "legacy", "1.0.0", "")
	envV2 := models.NewEnv(name+"-2.0.0", name, "legacy", "2.0.0", "")
	storage := &stubEnvStorage{
		envsByKey: map[string]*models.Env{
			name + "-1.0.0": envV1,
			name + "-2.0.0": envV2,
		},
		versionsByName: map[string][]string{
			name: {"1.0.0", "2.0.0"},
		},
	}
	ctrl := NewEnvController(storage, nil, nil, nil)
	router := gin.New()
	ctrl.RegisterEnvRoutes(router)

	req := httptest.NewRequest(http.MethodGet, "/env-detail?name="+url.QueryEscape(name)+"&version=latest", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d; body=%s", http.StatusOK, rec.Code, rec.Body.String())
	}

	var resp struct {
		Success bool `json:"success"`
		Data    struct {
			Name     string   `json:"name"`
			Version  string   `json:"version"`
			Versions []string `json:"versions"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if !resp.Success {
		t.Fatalf("expected success response: %s", rec.Body.String())
	}
	if resp.Data.Version != "2.0.0" {
		t.Fatalf("unexpected latest version: %q", resp.Data.Version)
	}
	if len(resp.Data.Versions) != 2 || resp.Data.Versions[0] != "2.0.0" {
		t.Fatalf("unexpected versions: %v", resp.Data.Versions)
	}
}

func TestGetEnvDetailCompatRequiresName(t *testing.T) {
	gin.SetMode(gin.TestMode)

	ctrl := NewEnvController(&stubEnvStorage{}, nil, nil, nil)
	router := gin.New()
	ctrl.RegisterEnvRoutes(router)

	req := httptest.NewRequest(http.MethodGet, "/env-detail", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d; body=%s", http.StatusBadRequest, rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "Missing required query parameter: name") {
		t.Fatalf("unexpected response body: %s", rec.Body.String())
	}
}
