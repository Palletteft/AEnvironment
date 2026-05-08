package worker

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeTaskFile(t *testing.T, dir string, task Task) {
	t.Helper()

	data, err := json.Marshal(task)
	if err != nil {
		t.Fatalf("marshal task: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, task.ID+".json"), data, 0o644); err != nil {
		t.Fatalf("write task file: %v", err)
	}
}

func TestLoadPersistedTasksDropsCompletedLogs(t *testing.T) {
	storeDir := t.TempDir()
	workDir := t.TempDir()
	now := time.Now()

	writeTaskFile(t, storeDir, Task{
		ID:         "done-task",
		EnvName:    "demo",
		Version:    "1.0.0",
		USSUrl:     "s3://demo",
		Status:     StatusSuccess,
		CreatedAt:  now.Add(-2 * time.Hour),
		FinishedAt: &now,
		Logs:       []string{"line1", "line2"},
	})

	started := now.Add(-time.Minute)
	writeTaskFile(t, storeDir, Task{
		ID:        "running-task",
		EnvName:   "demo",
		Version:   "1.0.0",
		USSUrl:    "s3://demo",
		Status:    StatusRunning,
		CreatedAt: now.Add(-10 * time.Minute),
		StartedAt: &started,
		Logs:      []string{"still working"},
	})

	pool := NewPool(1, workDir, storeDir, "", "", 0)
	pool.loadPersistedTasks()

	doneTask, ok := pool.GetTask("done-task")
	if !ok {
		t.Fatalf("done task not loaded")
	}
	if got := len(doneTask.Snapshot().Logs); got != 0 {
		t.Fatalf("completed task logs should be dropped from memory, got %d", got)
	}

	runningTask, ok := pool.GetTask("running-task")
	if !ok {
		t.Fatalf("running task not loaded")
	}
	snap := runningTask.Snapshot()
	if snap.Status != StatusPending {
		t.Fatalf("running task should be re-queued as pending, got %s", snap.Status)
	}
	if got := len(snap.Logs); got != 2 {
		t.Fatalf("running task logs should be kept in memory, got %d", got)
	}
	if snap.Logs[1] != "[restart] re-queued after server restart" {
		t.Fatalf("unexpected restart marker: %q", snap.Logs[1])
	}
}

func TestGetTaskSnapshotLoadsCompletedLogsFromDisk(t *testing.T) {
	storeDir := t.TempDir()
	workDir := t.TempDir()
	now := time.Now()

	writeTaskFile(t, storeDir, Task{
		ID:         "done-task",
		EnvName:    "demo",
		Version:    "1.0.0",
		USSUrl:     "s3://demo",
		Status:     StatusFailed,
		CreatedAt:  now.Add(-time.Hour),
		FinishedAt: &now,
		Logs:       []string{"line1", "line2", "line3"},
		Error:      "boom",
	})

	pool := NewPool(1, workDir, storeDir, "", "", 0)
	pool.loadPersistedTasks()

	inMemoryTask, ok := pool.GetTask("done-task")
	if !ok {
		t.Fatalf("done task not loaded")
	}
	if got := len(inMemoryTask.Snapshot().Logs); got != 0 {
		t.Fatalf("completed task logs should not stay in memory, got %d", got)
	}

	snap, ok := pool.GetTaskSnapshot("done-task")
	if !ok {
		t.Fatalf("GetTaskSnapshot returned missing task")
	}
	if got := len(snap.Logs); got != 3 {
		t.Fatalf("GetTaskSnapshot should restore logs from disk, got %d", got)
	}
	if snap.Error != "boom" {
		t.Fatalf("expected error field to round-trip, got %q", snap.Error)
	}
}

func TestPersistTaskDropsCompletedLogsAfterWrite(t *testing.T) {
	storeDir := t.TempDir()
	workDir := t.TempDir()
	now := time.Now()

	pool := NewPool(1, workDir, storeDir, "", "", 0)
	task := &Task{
		ID:         "done-task",
		EnvName:    "demo",
		Version:    "1.0.0",
		USSUrl:     "s3://demo",
		Status:     StatusSuccess,
		CreatedAt:  now.Add(-time.Minute),
		FinishedAt: &now,
		Logs:       []string{"line1", "line2"},
	}

	pool.persistTask(task)

	if got := len(task.Snapshot().Logs); got != 0 {
		t.Fatalf("completed task logs should be dropped after persist, got %d", got)
	}

	snap, err := pool.readTaskSnapshot(task.ID)
	if err != nil {
		t.Fatalf("read persisted task: %v", err)
	}
	if got := len(snap.Logs); got != 2 {
		t.Fatalf("persisted task should retain logs on disk, got %d", got)
	}
}

func TestSubmitDefaultsSandboxTemplatePreparationOff(t *testing.T) {
	pool := NewPool(1, t.TempDir(), t.TempDir(), "", "", 0)

	task := pool.Submit("demo", "1.0.0", "uss://demo")

	if task.Snapshot().PrepareSandboxTemplate {
		t.Fatalf("direct build-bot trigger should not prepare sandbox template by default")
	}
}

func TestSubmitCanEnableSandboxTemplatePreparation(t *testing.T) {
	pool := NewPool(1, t.TempDir(), t.TempDir(), "", "", 0)

	task := pool.Submit("demo", "1.0.0", "uss://demo", SubmitOptions{PrepareSandboxTemplate: true})

	if !task.Snapshot().PrepareSandboxTemplate {
		t.Fatalf("expected sandbox template preparation to be enabled")
	}
}
