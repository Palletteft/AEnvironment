package controller

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	apimodels "api-service/models"
	"api-service/service"
	backendmodel "envhub/models"

	"github.com/gin-gonic/gin"
)

type stubEnvInstanceService struct {
	createCalls int
	lastReq     *backendmodel.Env
}

func cloneDeployConfig(in map[string]interface{}) map[string]interface{} {
	if in == nil {
		return nil
	}
	out := make(map[string]interface{}, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func (s *stubEnvInstanceService) GetEnvInstance(id string) (*apimodels.EnvInstance, error) {
	return nil, nil
}

func (s *stubEnvInstanceService) CreateEnvInstance(req *backendmodel.Env) (*apimodels.EnvInstance, error) {
	s.createCalls++
	cloned := *req
	cloned.DeployConfig = cloneDeployConfig(req.DeployConfig)
	s.lastReq = &cloned
	return &apimodels.EnvInstance{
		ID:        "instance-1",
		Status:    apimodels.EnvInstanceStatusRunning.String(),
		CreatedAt: "2026-04-09 10:00:00",
		UpdatedAt: "2026-04-09 10:00:00",
		IP:        "sandbox.example.com",
	}, nil
}

func (s *stubEnvInstanceService) DeleteEnvInstance(id string) error {
	return nil
}

func (s *stubEnvInstanceService) ListEnvInstances(envName string) ([]*apimodels.EnvInstance, error) {
	return nil, nil
}

func (s *stubEnvInstanceService) Warmup(req *backendmodel.Env) error {
	return nil
}

func (s *stubEnvInstanceService) Cleanup() error {
	return nil
}

func newTestEnvInstanceRouter(t *testing.T, env *backendmodel.Env, svc service.EnvInstanceService) (*gin.Engine, func()) {
	t.Helper()

	backendServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/env/"+env.Name+"/"+env.Version {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(apimodels.ClientResponse[backendmodel.Env]{
			Success: true,
			Code:    0,
			Data:    *env,
		})
	}))

	registry := service.NewEnvInstanceServiceRegistry()
	registry.Register(service.DefaultBackend, svc)

	backendClient, err := service.NewBackendClient(backendServer.URL, 16, time.Minute)
	if err != nil {
		t.Fatalf("NewBackendClient: %v", err)
	}

	ctrl := NewEnvInstanceController(registry, backendClient, nil, nil)
	router := gin.New()
	router.POST("/env-instance", ctrl.CreateEnvInstance)
	return router, backendServer.Close
}

func TestCreateEnvInstance_PropagatesResourceOverridesForSandbox(t *testing.T) {
	gin.SetMode(gin.TestMode)

	env := &backendmodel.Env{
		Name:    "demo",
		Version: "1.0.0",
		Backend: service.DefaultBackend,
		DeployConfig: map[string]interface{}{
			"sandbox_template": "base",
			"cpu":              "1",
			"memory":           "2Gi",
		},
	}
	stub := &stubEnvInstanceService{}
	router, cleanup := newTestEnvInstanceRouter(t, env, stub)
	defer cleanup()

	body := bytes.NewBufferString(`{"envName":"demo@1.0.0","cpu":"2C","memory":"4Gi"}`)
	req := httptest.NewRequest(http.MethodPost, "/env-instance", body)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", w.Code, w.Body.String())
	}
	if stub.createCalls != 1 {
		t.Fatalf("expected CreateEnvInstance to be called once, got %d", stub.createCalls)
	}
	if got := stub.lastReq.DeployConfig["cpu"]; got != "2C" {
		t.Fatalf("expected request cpu override to be propagated, got %#v", got)
	}
	if got := stub.lastReq.DeployConfig["memory"]; got != "4Gi" {
		t.Fatalf("expected request memory override to be propagated, got %#v", got)
	}
	if override, _ := stub.lastReq.DeployConfig["__aenv_instance_cpu_override"].(bool); !override {
		t.Fatalf("expected cpu override marker to be set before service call")
	}
	if override, _ := stub.lastReq.DeployConfig["__aenv_instance_memory_override"].(bool); !override {
		t.Fatalf("expected memory override marker to be set before service call")
	}

	var resp apimodels.ClientResponse[apimodels.EnvInstance]
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}
	if resp.Data.Env == nil {
		t.Fatalf("expected response env to be populated")
	}
	if got := resp.Data.Env.DeployConfig["cpu"]; got != "2C" {
		t.Fatalf("expected response cpu override to remain visible, got %#v", got)
	}
	if got := resp.Data.Env.DeployConfig["memory"]; got != "4Gi" {
		t.Fatalf("expected response memory override to remain visible, got %#v", got)
	}
	if len(resp.Data.Env.DeployConfig) != 3 {
		t.Fatalf("expected internal override markers to be removed from response, got deployConfig=%#v", resp.Data.Env.DeployConfig)
	}
}

func TestCreateEnvInstance_RejectsInvalidCPUOverride(t *testing.T) {
	gin.SetMode(gin.TestMode)

	env := &backendmodel.Env{
		Name:    "demo",
		Version: "1.0.0",
		Backend: service.DefaultBackend,
		DeployConfig: map[string]interface{}{
			"sandbox_template": "base",
		},
	}
	stub := &stubEnvInstanceService{}
	router, cleanup := newTestEnvInstanceRouter(t, env, stub)
	defer cleanup()

	body := bytes.NewBufferString(`{"envName":"demo@1.0.0","cpu":"0.5C"}`)
	req := httptest.NewRequest(http.MethodPost, "/env-instance", body)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d: %s", w.Code, w.Body.String())
	}
	if stub.createCalls != 0 {
		t.Fatalf("expected service CreateEnvInstance not to be called, got %d", stub.createCalls)
	}
}

func TestCreateEnvInstance_RejectsOverridesForCustomSandboxTemplate(t *testing.T) {
	gin.SetMode(gin.TestMode)

	env := &backendmodel.Env{
		Name:    "demo",
		Version: "1.0.0",
		Backend: service.DefaultBackend,
		DeployConfig: map[string]interface{}{
			"sandbox_template": "custom-template",
		},
	}
	stub := &stubEnvInstanceService{}
	router, cleanup := newTestEnvInstanceRouter(t, env, stub)
	defer cleanup()

	body := bytes.NewBufferString(`{"envName":"demo@1.0.0","memory":"8Gi"}`)
	req := httptest.NewRequest(http.MethodPost, "/env-instance", body)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d: %s", w.Code, w.Body.String())
	}
	if stub.createCalls != 0 {
		t.Fatalf("expected service CreateEnvInstance not to be called, got %d", stub.createCalls)
	}
}

func TestCreateEnvInstance_AcceptsCaseInsensitiveBaseSandboxTemplate(t *testing.T) {
	gin.SetMode(gin.TestMode)

	env := &backendmodel.Env{
		Name:    "demo",
		Version: "1.0.0",
		Backend: service.DefaultBackend,
		DeployConfig: map[string]interface{}{
			"sandbox_template": "Base",
		},
	}
	stub := &stubEnvInstanceService{}
	router, cleanup := newTestEnvInstanceRouter(t, env, stub)
	defer cleanup()

	body := bytes.NewBufferString(`{"envName":"demo@1.0.0","cpu":"2C"}`)
	req := httptest.NewRequest(http.MethodPost, "/env-instance", body)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", w.Code, w.Body.String())
	}
	if stub.createCalls != 1 {
		t.Fatalf("expected service CreateEnvInstance to be called once, got %d", stub.createCalls)
	}
}
