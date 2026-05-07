package controller

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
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
		if r.Method != http.MethodGet || r.URL.Path != "/env-detail" ||
			r.URL.Query().Get("name") != env.Name || r.URL.Query().Get("version") != env.Version {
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
	registry.Register(env.Backend, svc)

	backendClient, err := service.NewBackendClient(backendServer.URL, 16, time.Minute)
	if err != nil {
		t.Fatalf("NewBackendClient: %v", err)
	}

	ctrl := NewEnvInstanceController(registry, backendClient, nil, nil)
	router := gin.New()
	router.POST("/env-instance", ctrl.CreateEnvInstance)
	return router, backendServer.Close
}

func TestCreateEnvInstance_IgnoresResourceOverridesForSandbox(t *testing.T) {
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
	if got := stub.lastReq.DeployConfig["cpu"]; got != "1" {
		t.Fatalf("expected sandbox to keep env cpu, got %#v", got)
	}
	if got := stub.lastReq.DeployConfig["memory"]; got != "2Gi" {
		t.Fatalf("expected sandbox to keep env memory, got %#v", got)
	}
	if _, ok := stub.lastReq.DeployConfig["__aenv_instance_cpu_override"]; ok {
		t.Fatalf("expected sandbox override marker to be absent")
	}
	if _, ok := stub.lastReq.DeployConfig["__aenv_instance_memory_override"]; ok {
		t.Fatalf("expected sandbox override marker to be absent")
	}

	var resp apimodels.ClientResponse[apimodels.EnvInstance]
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}
	if resp.Data.Env == nil {
		t.Fatalf("expected response env to be populated")
	}
	if got := resp.Data.Env.DeployConfig["cpu"]; got != "1" {
		t.Fatalf("expected response to keep original sandbox cpu, got %#v", got)
	}
	if got := resp.Data.Env.DeployConfig["memory"]; got != "2Gi" {
		t.Fatalf("expected response to keep original sandbox memory, got %#v", got)
	}
	if len(resp.Data.Env.DeployConfig) != 3 {
		t.Fatalf("expected sandbox response deployConfig to remain unchanged, got %#v", resp.Data.Env.DeployConfig)
	}
}

func TestCreateEnvInstance_IgnoresRequestOverridesForCustomSandboxTemplate(t *testing.T) {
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

	if w.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", w.Code, w.Body.String())
	}
	if stub.createCalls != 1 {
		t.Fatalf("expected service CreateEnvInstance to be called once, got %d", stub.createCalls)
	}
}

func TestCreateEnvInstance_PropagatesResourceOverridesForNonSandbox(t *testing.T) {
	gin.SetMode(gin.TestMode)

	env := &backendmodel.Env{
		Name:         "demo",
		Version:      "1.0.0",
		Backend:      "local",
		DeployConfig: map[string]interface{}{},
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
		t.Fatalf("expected service CreateEnvInstance to be called once, got %d", stub.createCalls)
	}
	if got := stub.lastReq.DeployConfig["cpu"]; got != "2C" {
		t.Fatalf("expected non-sandbox cpu override to be propagated, got %#v", got)
	}
	if got := stub.lastReq.DeployConfig["memory"]; got != "4Gi" {
		t.Fatalf("expected non-sandbox memory override to be propagated, got %#v", got)
	}
}

func TestCreateEnvInstance_RejectsInvalidCPUOverrideForNonSandbox(t *testing.T) {
	gin.SetMode(gin.TestMode)

	env := &backendmodel.Env{
		Name:         "demo",
		Version:      "1.0.0",
		Backend:      "local",
		DeployConfig: map[string]interface{}{},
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

func TestBuildBotEnvInstanceCreateMatchesOldRouteContractWithSeparateLocalScheduler(t *testing.T) {
	gin.SetMode(gin.TestMode)

	env := &backendmodel.Env{
		Name:         "demo",
		Version:      "1.0.0",
		Backend:      "local",
		DeployConfig: map[string]interface{}{},
	}
	backendServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/env-detail" ||
			r.URL.Query().Get("name") != env.Name || r.URL.Query().Get("version") != env.Version {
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
	defer backendServer.Close()

	backendClient, err := service.NewBackendClient(backendServer.URL, 16, time.Minute)
	if err != nil {
		t.Fatalf("NewBackendClient: %v", err)
	}

	oldLocal := &stubEnvInstanceService{}
	oldRegistry := service.NewEnvInstanceServiceRegistry()
	oldRegistry.Register("local", oldLocal)
	oldCtrl := NewEnvInstanceController(oldRegistry, backendClient, nil, nil)

	pooledLocal := &stubEnvInstanceService{}
	pooledRegistry := service.NewEnvInstanceServiceRegistry()
	pooledRegistry.Register("local", pooledLocal)
	pooledCtrl := NewEnvInstanceController(pooledRegistry, backendClient, nil, nil)

	router := gin.New()
	router.POST("/env-instance", oldCtrl.CreateEnvInstance)
	router.POST("/build-bot/env-instance", pooledCtrl.CreateEnvInstance)

	requestBody := `{"envName":"demo@1.0.0","ttl":"30m","cpu":"2C","memory":"4Gi"}`
	oldResp := performJSONRequest(router, http.MethodPost, "/env-instance", requestBody)
	newResp := performJSONRequest(router, http.MethodPost, "/build-bot/env-instance", requestBody)

	if oldResp.Code != http.StatusOK {
		t.Fatalf("old route status=%d body=%s", oldResp.Code, oldResp.Body.String())
	}
	if newResp.Code != http.StatusOK {
		t.Fatalf("new route status=%d body=%s", newResp.Code, newResp.Body.String())
	}
	if oldLocal.createCalls != 1 {
		t.Fatalf("expected old local service to be called once, got %d", oldLocal.createCalls)
	}
	if pooledLocal.createCalls != 1 {
		t.Fatalf("expected pooled local service to be called once, got %d", pooledLocal.createCalls)
	}

	var oldBody map[string]interface{}
	var newBody map[string]interface{}
	if err := json.Unmarshal(oldResp.Body.Bytes(), &oldBody); err != nil {
		t.Fatalf("decode old route response: %v", err)
	}
	if err := json.Unmarshal(newResp.Body.Bytes(), &newBody); err != nil {
		t.Fatalf("decode new route response: %v", err)
	}
	if !reflect.DeepEqual(oldBody, newBody) {
		t.Fatalf("new route response contract changed:\nold=%#v\nnew=%#v", oldBody, newBody)
	}

	if !reflect.DeepEqual(oldLocal.lastReq.DeployConfig, pooledLocal.lastReq.DeployConfig) {
		t.Fatalf("new route request handling changed:\nold=%#v\nnew=%#v", oldLocal.lastReq.DeployConfig, pooledLocal.lastReq.DeployConfig)
	}
	if oldLocal.lastReq == pooledLocal.lastReq {
		t.Fatalf("expected the routes to dispatch through different local scheduler services")
	}
}

func performJSONRequest(router *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}
