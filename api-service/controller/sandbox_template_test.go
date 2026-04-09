package controller

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"api-service/service"

	sandboxtemplate "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go/template"
	"github.com/gin-gonic/gin"
)

type stubSandboxTemplateService struct {
	createCalls []service.SandboxTemplateCreateSpec
	createResp  *sandboxtemplate.TemplateInfo
	createErr   error
	getResp     *sandboxtemplate.TemplateInfo
	getErr      error
}

func (s *stubSandboxTemplateService) CreateTemplate(spec service.SandboxTemplateCreateSpec) (*sandboxtemplate.TemplateInfo, error) {
	s.createCalls = append(s.createCalls, spec)
	if s.createErr != nil {
		return nil, s.createErr
	}
	return s.createResp, nil
}

func (s *stubSandboxTemplateService) GetTemplate(name string) (*sandboxtemplate.TemplateInfo, error) {
	if s.getErr != nil {
		return nil, s.getErr
	}
	return s.getResp, nil
}

func newTestSandboxTemplateRouter(t *testing.T, svc sandboxTemplateControllerService) *gin.Engine {
	t.Helper()

	ctrl := NewSandboxTemplateController(svc)
	router := gin.New()
	router.POST("/sandbox-template", ctrl.Create)
	router.GET("/sandbox-template/:name", ctrl.Get)
	return router
}

func TestCreateSandboxTemplate_Defaults(t *testing.T) {
	gin.SetMode(gin.TestMode)

	svc := &stubSandboxTemplateService{
		createResp: &sandboxtemplate.TemplateInfo{
			TemplateName:    "custom-template",
			RefImage:        "harbor.example.com/custom:1.0.0",
			CpuCount:        2,
			MemoryMb:        4096,
			Port:            49999,
			HealthCheckPort: 49999,
			WarmUpReplica:   1,
		},
	}
	router := newTestSandboxTemplateRouter(t, svc)

	body := bytes.NewBufferString(`{"name":"custom-template","ref_image":"harbor.example.com/custom:1.0.0","cpu":"2C","memory":"4Gi"}`)
	req := httptest.NewRequest(http.MethodPost, "/sandbox-template", body)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", w.Code, w.Body.String())
	}
	if len(svc.createCalls) != 1 {
		t.Fatalf("expected 1 create call, got %d", len(svc.createCalls))
	}
	if svc.createCalls[0].Name != "custom-template" {
		t.Fatalf("expected name custom-template, got %#v", svc.createCalls[0])
	}
}

func TestCreateSandboxTemplate_RejectsInvalidCPU(t *testing.T) {
	gin.SetMode(gin.TestMode)

	svc := &stubSandboxTemplateService{
		createErr: &service.SandboxTemplateValidationError{Message: "cpu must be a positive integer like 2 or 2C"},
	}
	router := newTestSandboxTemplateRouter(t, svc)

	body := bytes.NewBufferString(`{"name":"custom-template","ref_image":"harbor.example.com/custom:1.0.0","cpu":"0.5C","memory":"4Gi"}`)
	req := httptest.NewRequest(http.MethodPost, "/sandbox-template", body)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d: %s", w.Code, w.Body.String())
	}
}

func TestGetSandboxTemplate_ReturnsTemplate(t *testing.T) {
	gin.SetMode(gin.TestMode)

	svc := &stubSandboxTemplateService{
		getResp: &sandboxtemplate.TemplateInfo{
			TemplateName: "custom-template",
			RefImage:     "harbor.example.com/custom:1.0.0",
			CpuCount:     2,
			MemoryMb:     4096,
		},
	}
	router := newTestSandboxTemplateRouter(t, svc)

	req := httptest.NewRequest(http.MethodGet, "/sandbox-template/custom-template", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp struct {
		Success bool                         `json:"success"`
		Data    sandboxtemplate.TemplateInfo `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to parse response: %v", err)
	}
	if !resp.Success || resp.Data.TemplateName != "custom-template" {
		t.Fatalf("unexpected response: %#v", resp)
	}
}

func TestGetSandboxTemplate_ReturnsNotFound(t *testing.T) {
	gin.SetMode(gin.TestMode)

	svc := &stubSandboxTemplateService{
		getErr: fmt.Errorf("failed to get sandbox template %q: not found", "missing-template"),
	}
	router := newTestSandboxTemplateRouter(t, svc)

	req := httptest.NewRequest(http.MethodGet, "/sandbox-template/missing-template", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("expected status 404, got %d: %s", w.Code, w.Body.String())
	}
}
