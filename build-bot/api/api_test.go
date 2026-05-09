package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"build_bot/worker"
)

func TestTriggerDefaultsSandboxTemplatePreparationOff(t *testing.T) {
	pool := worker.NewPool(1, t.TempDir(), t.TempDir(), "", "", 0)
	server := NewServer(pool, 0)

	req := httptest.NewRequest(http.MethodPost, "/api/trigger", strings.NewReader(`{"env_name":"demo","version":"1.0.0","uss_url":"uss://demo"}`))
	req.Header.Set("Content-Type", "application/json")
	resp := httptest.NewRecorder()
	server.mux.ServeHTTP(resp, req)

	if resp.Code != http.StatusAccepted {
		t.Fatalf("trigger status=%d body=%s", resp.Code, resp.Body.String())
	}
	tasks := pool.ListTasks()
	if len(tasks) != 1 {
		t.Fatalf("expected 1 task, got %d", len(tasks))
	}
	if tasks[0].PrepareSandboxTemplate {
		t.Fatalf("expected direct trigger to leave sandbox template preparation off")
	}
}

func TestTriggerCanEnableSandboxTemplatePreparation(t *testing.T) {
	pool := worker.NewPool(1, t.TempDir(), t.TempDir(), "", "", 0)
	server := NewServer(pool, 0)

	req := httptest.NewRequest(http.MethodPost, "/api/trigger", strings.NewReader(`{"env_name":"demo","version":"1.0.0","uss_url":"uss://demo","prepare_sandbox_template":true}`))
	req.Header.Set("Content-Type", "application/json")
	resp := httptest.NewRecorder()
	server.mux.ServeHTTP(resp, req)

	if resp.Code != http.StatusAccepted {
		t.Fatalf("trigger status=%d body=%s", resp.Code, resp.Body.String())
	}
	tasks := pool.ListTasks()
	if len(tasks) != 1 {
		t.Fatalf("expected 1 task, got %d", len(tasks))
	}
	if !tasks[0].PrepareSandboxTemplate {
		t.Fatalf("expected sandbox template preparation to be enabled")
	}
}

func TestTriggerReturnsInsufficientStorageOnDiskHardLimit(t *testing.T) {
	config := worker.DefaultGCConfig()
	config.DiskHardPercent = 90
	pool := worker.NewPoolWithGCConfig(1, t.TempDir(), t.TempDir(), "", "", 0, config)
	pool.SetDiskUsageFuncForTest(func(string) (worker.DiskUsage, error) {
		return worker.DiskUsage{UsedPercent: 91}, nil
	})
	server := NewServer(pool, 0)

	req := httptest.NewRequest(http.MethodPost, "/api/trigger", strings.NewReader(`{"env_name":"demo","version":"1.0.0","uss_url":"uss://demo"}`))
	req.Header.Set("Content-Type", "application/json")
	resp := httptest.NewRecorder()
	server.mux.ServeHTTP(resp, req)

	if resp.Code != http.StatusInsufficientStorage {
		t.Fatalf("trigger status=%d body=%s", resp.Code, resp.Body.String())
	}
	if !strings.Contains(resp.Body.String(), worker.ErrDiskHardLimit.Error()) {
		t.Fatalf("response should mention hard limit, body=%s", resp.Body.String())
	}
}
