package worker

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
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

func TestCleanupAfterTerminalStatusDoesNotOverwritePersistedLogs(t *testing.T) {
	storeDir := t.TempDir()
	workDir := t.TempDir()
	buildDir := filepath.Join(workDir, "done-task")
	if err := os.MkdirAll(buildDir, 0o755); err != nil {
		t.Fatalf("create build dir: %v", err)
	}
	now := time.Now()

	pool := NewPool(1, workDir, storeDir, "", "", 0)
	task := &Task{
		ID:         "done-task",
		EnvName:    "demo",
		Version:    "1.0.0",
		USSUrl:     "s3://demo",
		Status:     StatusFailed,
		CreatedAt:  now.Add(-time.Minute),
		FinishedAt: &now,
		Logs:       []string{"real build log", "real error"},
		Error:      "boom",
	}
	pool.persistTask(task)

	pool.cleanupBuildDirAndPersistIfActive(task, workDir, buildDir)

	if _, err := os.Stat(buildDir); !os.IsNotExist(err) {
		t.Fatalf("expected build dir to be removed, stat err=%v", err)
	}
	if got := len(task.Snapshot().Logs); got != 0 {
		t.Fatalf("completed task logs should be dropped from memory after cleanup, got %d", got)
	}
	snap, err := pool.readTaskSnapshot(task.ID)
	if err != nil {
		t.Fatalf("read persisted task: %v", err)
	}
	if got := len(snap.Logs); got != 2 {
		t.Fatalf("cleanup should not overwrite persisted terminal logs, got %d logs: %#v", got, snap.Logs)
	}
	if snap.Logs[0] != "real build log" || snap.Logs[1] != "real error" {
		t.Fatalf("unexpected persisted logs: %#v", snap.Logs)
	}
}

func TestSubmitDefaultsSandboxTemplatePreparationOff(t *testing.T) {
	pool := NewPool(1, t.TempDir(), t.TempDir(), "", "", 0)

	task, _, err := pool.Submit("demo", "1.0.0", "uss://demo")
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}

	if task.Snapshot().PrepareSandboxTemplate {
		t.Fatalf("direct build-bot trigger should not prepare sandbox template by default")
	}
}

func TestSubmitCanEnableSandboxTemplatePreparation(t *testing.T) {
	pool := NewPool(1, t.TempDir(), t.TempDir(), "", "", 0)

	task, _, err := pool.Submit("demo", "1.0.0", "uss://demo", SubmitOptions{PrepareSandboxTemplate: true})
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}

	if !task.Snapshot().PrepareSandboxTemplate {
		t.Fatalf("expected sandbox template preparation to be enabled")
	}
}

func TestSubmitWhileStoppingRejectsWithoutPersistingTask(t *testing.T) {
	storeDir := t.TempDir()
	pool := NewPool(1, t.TempDir(), storeDir, "", "", 0)
	for i := 0; i < cap(pool.queue); i++ {
		pool.queue <- &Task{ID: "queued"}
	}
	close(pool.stopCh)

	task, created, err := pool.Submit("demo", "1.0.0", "uss://demo")

	if err == nil || err.Error() != "worker pool is stopping" {
		t.Fatalf("expected stopping error, got %v", err)
	}
	if task != nil {
		t.Fatalf("stopped pool should not return a task")
	}
	if created {
		t.Fatalf("stopped pool should not report created task")
	}
	if got := len(pool.ListTasks()); got != 0 {
		t.Fatalf("stopped submit should remove task from memory, got %d task(s)", got)
	}
	entries, err := os.ReadDir(storeDir)
	if err != nil {
		t.Fatalf("read store dir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("stopped submit should remove persisted task, got entries %#v", entries)
	}
}

func TestParseDockerPoolsJSON(t *testing.T) {
	pools, err := ParseDockerPoolsJSON(`[{"id":"pool-1","socket":"unix:///run/docker-1.sock","work_dir":"/tmp/w1","home_dir":"/tmp/h1","workers":2}]`)
	if err != nil {
		t.Fatalf("ParseDockerPoolsJSON: %v", err)
	}
	if len(pools) != 1 {
		t.Fatalf("pool count=%d want 1", len(pools))
	}
	if pools[0].ID != "pool-1" || pools[0].Socket != "unix:///run/docker-1.sock" || pools[0].Workers != 2 {
		t.Fatalf("unexpected pool: %#v", pools[0])
	}
}

func TestWithDockerPoolsSetsWorkerCapacity(t *testing.T) {
	pool := NewPool(1, t.TempDir(), t.TempDir(), "", "", 0, WithDockerPools([]DockerPool{
		{ID: "pool-1", Socket: "unix:///run/docker-1.sock", WorkDir: t.TempDir(), Workers: 2},
		{ID: "pool-2", Socket: "unix:///run/docker-2.sock", WorkDir: t.TempDir(), Workers: 3},
	}))

	if pool.workers != 5 {
		t.Fatalf("workers=%d want sum of docker pool workers 5", pool.workers)
	}
	if len(pool.dockerPools) != 2 {
		t.Fatalf("docker pool count=%d want 2", len(pool.dockerPools))
	}
}

func TestSubmitRejectsWhenDiskHardLimitExceeded(t *testing.T) {
	config := DefaultGCConfig()
	config.DiskHardPercent = 90
	pool := NewPoolWithGCConfig(1, t.TempDir(), t.TempDir(), "", "", 0, config)
	pool.diskUsage = func(string) (DiskUsage, error) {
		return DiskUsage{UsedPercent: 91}, nil
	}

	task, created, err := pool.Submit("demo", "1.0.0", "uss://demo")

	if !errors.Is(err, ErrDiskHardLimit) {
		t.Fatalf("expected ErrDiskHardLimit, got %v", err)
	}
	if task != nil {
		t.Fatalf("hard limit should not create task")
	}
	if created {
		t.Fatalf("hard limit should not report created task")
	}
	if got := len(pool.ListTasks()); got != 0 {
		t.Fatalf("hard limit should not persist task, got %d tasks", got)
	}
}

func TestWorkerWaitsForDiskResumeBelowSoftLimit(t *testing.T) {
	config := DefaultGCConfig()
	config.DiskSoftPercent = 80
	config.DiskResumePercent = 70
	config.GCInterval = time.Hour
	config.DiskCheckInterval = time.Millisecond
	pool := NewPoolWithGCConfig(1, t.TempDir(), t.TempDir(), "", "", 0, config)

	checks := 0
	gcRuns := 0
	pool.diskUsage = func(string) (DiskUsage, error) {
		checks++
		if checks < 3 {
			return DiskUsage{UsedPercent: 85, TotalBytes: 1000}, nil
		}
		return DiskUsage{UsedPercent: 69, TotalBytes: 1000}, nil
	}
	pool.dockerPrune = func(context.Context, string, uint64) (string, error) {
		gcRuns++
		return "fake prune", nil
	}

	task := &Task{
		ID:        "queued-task",
		EnvName:   "demo",
		Version:   "1.0.0",
		USSUrl:    "uss://demo",
		Status:    StatusPending,
		CreatedAt: time.Now(),
		Logs:      []string{},
	}

	if err := pool.waitForDiskCapacity(task, pool.dockerPools[0]); err != nil {
		t.Fatalf("waitForDiskCapacity: %v", err)
	}
	if checks != 3 {
		t.Fatalf("expected worker to wait until resume threshold, got %d checks", checks)
	}
	if gcRuns != 1 {
		t.Fatalf("expected one GC run, got %d", gcRuns)
	}
	logs := task.Snapshot().Logs
	if len(logs) == 0 || logs[0] == "" {
		t.Fatalf("expected disk wait log, got %#v", logs)
	}
}

func TestDefaultDockerPruneRunsBuilderAndSystemPruneOnSocket(t *testing.T) {
	binDir := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "docker.log")
	dockerPath := filepath.Join(binDir, "docker")
	script := `#!/bin/sh
printf '%s|%s\n' "$DOCKER_HOST" "$*" >> "$DOCKER_LOG"
if [ "$*" = "builder prune -af --keep-storage 12345" ]; then
  echo builder-pruned
  exit 0
fi
if [ "$*" = "system prune -af --volumes" ]; then
  echo system-pruned
  exit 0
fi
echo "unexpected args: $*" >&2
exit 2
`
	if err := os.WriteFile(dockerPath, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake docker: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("DOCKER_LOG", logPath)

	output, err := defaultDockerPrune(context.Background(), "unix:///run/aenv-docker/docker-1.sock", 12345)

	if err != nil {
		t.Fatalf("defaultDockerPrune: %v output=%s", err, output)
	}
	if !strings.Contains(output, "builder-pruned") || !strings.Contains(output, "system-pruned") {
		t.Fatalf("expected combined prune output, got %q", output)
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read docker log: %v", err)
	}
	log := string(data)
	if !strings.Contains(log, "unix:///run/aenv-docker/docker-1.sock|builder prune -af --keep-storage 12345") {
		t.Fatalf("builder prune did not target expected socket/args: %q", log)
	}
	if !strings.Contains(log, "unix:///run/aenv-docker/docker-1.sock|system prune -af --volumes") {
		t.Fatalf("system prune did not target expected socket/args: %q", log)
	}
}
