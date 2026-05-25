package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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

func TestTriggerAcceptsAtDiskHardLimit(t *testing.T) {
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

	if resp.Code != http.StatusAccepted {
		t.Fatalf("trigger should accept at disk hard limit, got status=%d body=%s", resp.Code, resp.Body.String())
	}
	tasks := pool.ListTasks()
	if len(tasks) != 1 {
		t.Fatalf("expected 1 task queued, got %d", len(tasks))
	}
}

func TestListTasksStatusFilterPreservesGlobalCounts(t *testing.T) {
	pool := worker.NewPool(1, t.TempDir(), t.TempDir(), "", "", 0)
	server := NewServer(pool, 0)
	now := time.Now()

	failed, _, err := pool.Submit("failed-env", "1.0.0", "uss://failed")
	if err != nil {
		t.Fatalf("submit failed task: %v", err)
	}
	failed.Status = worker.StatusFailed
	failed.CreatedAt = now

	pending, _, err := pool.Submit("pending-env", "1.0.0", "uss://pending")
	if err != nil {
		t.Fatalf("submit pending task: %v", err)
	}
	pending.Status = worker.StatusPending
	pending.CreatedAt = now.Add(-time.Minute)

	success, _, err := pool.Submit("success-env", "1.0.0", "uss://success")
	if err != nil {
		t.Fatalf("submit success task: %v", err)
	}
	success.Status = worker.StatusSuccess
	success.CreatedAt = now.Add(-2 * time.Minute)

	req := httptest.NewRequest(http.MethodGet, "/api/tasks?status=success&page=1&limit=20", nil)
	resp := httptest.NewRecorder()
	server.mux.ServeHTTP(resp, req)

	if resp.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", resp.Code, resp.Body.String())
	}

	var body listTasksResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Total != 1 {
		t.Fatalf("expected one filtered success task, got total=%d", body.Total)
	}
	if len(body.Tasks) != 1 || body.Tasks[0].Status != worker.StatusSuccess {
		t.Fatalf("unexpected filtered tasks: %#v", body.Tasks)
	}
	if body.Counts.Success != 1 || body.Counts.Failed != 1 || body.Counts.Pending != 1 || body.Counts.Running != 0 {
		t.Fatalf("global counts were not preserved: %#v", body.Counts)
	}
}
