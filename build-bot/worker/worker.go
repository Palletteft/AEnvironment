package worker

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

type TaskStatus string

const (
	StatusPending TaskStatus = "pending"
	StatusRunning TaskStatus = "running"
	StatusSuccess TaskStatus = "success"
	StatusFailed  TaskStatus = "failed"
)

type Task struct {
	ID                     string       `json:"id"`
	EnvName                string       `json:"env_name"`
	Version                string       `json:"version"`
	USSUrl                 string       `json:"uss_url"`
	PrepareSandboxTemplate bool         `json:"prepare_sandbox_template,omitempty"`
	Status                 TaskStatus   `json:"status"`
	CreatedAt              time.Time    `json:"created_at"`
	StartedAt              *time.Time   `json:"started_at,omitempty"`
	FinishedAt             *time.Time   `json:"finished_at,omitempty"`
	Logs                   []string     `json:"logs"`
	Error                  string       `json:"error,omitempty"`
	mu                     sync.RWMutex `json:"-"`
}

func isTerminalStatus(status TaskStatus) bool {
	return status == StatusSuccess || status == StatusFailed
}

func (t *Task) appendLog(line string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.Logs = append(t.Logs, line)
}

func (t *Task) Snapshot() Task {
	t.mu.RLock()
	defer t.mu.RUnlock()
	cp := *t
	cp.Logs = make([]string, len(t.Logs))
	copy(cp.Logs, t.Logs)
	return cp
}

// SnapshotMeta returns a lightweight snapshot without logs, suitable for list responses.
func (t *Task) SnapshotMeta() Task {
	t.mu.RLock()
	defer t.mu.RUnlock()
	cp := *t
	cp.Logs = nil
	return cp
}

// Pool manages a persistent task queue and a pool of concurrent workers.
type Pool struct {
	workers  int
	workDir  string
	storeDir string
	// envhub backend base URL, e.g. http://envhub.internal
	envhubBase      string
	pipelineAPIKey  string
	taskTimeout     time.Duration
	imageSigner     ImageSigner
	templateManager AutoSandboxTemplateManager
	queue           chan *Task
	tasks           map[string]*Task
	mu              sync.RWMutex
	cancelFuncs     map[string]context.CancelFunc
	cancelMu        sync.Mutex
	gcMu            sync.Mutex
	stopCh          chan struct{}
	wg              sync.WaitGroup
}

type PoolOption func(*Pool)

type SubmitOptions struct {
	PrepareSandboxTemplate bool
}

func WithImageSigner(signer ImageSigner) PoolOption {
	return func(p *Pool) {
		p.imageSigner = signer
	}
}

func WithAutoSandboxTemplateManager(manager AutoSandboxTemplateManager) PoolOption {
	return func(p *Pool) {
		p.templateManager = manager
	}
}

func NewPool(workers int, workDir, storeDir, envhubBase, pipelineAPIKey string, taskTimeout time.Duration, opts ...PoolOption) *Pool {
	p := &Pool{
		workers:        workers,
		workDir:        workDir,
		storeDir:       storeDir,
		envhubBase:     envhubBase,
		pipelineAPIKey: pipelineAPIKey,
		taskTimeout:    taskTimeout,
		queue:          make(chan *Task, 200),
		tasks:          make(map[string]*Task),
		cancelFuncs:    make(map[string]context.CancelFunc),
		stopCh:         make(chan struct{}),
	}
	for _, opt := range opts {
		opt(p)
	}
	return p
}

// CancelTask cancels a running task by its ID. Returns true if the task was found and cancelled.
func (p *Pool) CancelTask(id string) bool {
	p.cancelMu.Lock()
	cancel, ok := p.cancelFuncs[id]
	p.cancelMu.Unlock()
	if ok {
		cancel()
	}
	return ok
}

// Start loads persisted tasks, re-queues pending ones, and starts workers.
func (p *Pool) Start() {
	if err := os.MkdirAll(p.storeDir, 0755); err != nil {
		log.Printf("warn: cannot create store dir: %v", err)
	}
	if err := p.runDockerSystemPrune(nil); err != nil {
		log.Printf("warn: startup docker prune failed: %v", err)
	}

	// Start workers first so the queue has consumers before we re-enqueue.
	for i := 0; i < p.workers; i++ {
		p.wg.Add(1)
		go p.runWorker(i)
	}

	p.loadPersistedTasks()
}

func (p *Pool) Stop() {
	close(p.stopCh)
	p.wg.Wait()
}

func (p *Pool) Submit(envName, version, ussURL string, opts ...SubmitOptions) *Task {
	var options SubmitOptions
	if len(opts) > 0 {
		options = opts[0]
	}
	t := &Task{
		ID:                     uuid.New().String(),
		EnvName:                envName,
		Version:                version,
		USSUrl:                 ussURL,
		PrepareSandboxTemplate: options.PrepareSandboxTemplate,
		Status:                 StatusPending,
		CreatedAt:              time.Now(),
		Logs:                   []string{},
	}
	p.mu.Lock()
	p.tasks[t.ID] = t
	p.mu.Unlock()
	p.persistTask(t)
	go func() { p.queue <- t }()
	return t
}

func (p *Pool) GetTask(id string) (*Task, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	t, ok := p.tasks[id]
	return t, ok
}

// GetTaskSnapshot returns a full task snapshot. Terminal tasks are loaded from disk
// so completed task logs do not need to stay resident in memory.
func (p *Pool) GetTaskSnapshot(id string) (Task, bool) {
	t, ok := p.GetTask(id)
	if !ok {
		return Task{}, false
	}
	snap := t.Snapshot()
	if !isTerminalStatus(snap.Status) {
		return snap, true
	}
	diskSnap, err := p.readTaskSnapshot(id)
	if err != nil {
		return snap, true
	}
	return diskSnap, true
}

func (p *Pool) ListTasks() []Task {
	p.mu.RLock()
	defer p.mu.RUnlock()
	result := make([]Task, 0, len(p.tasks))
	for _, t := range p.tasks {
		result = append(result, t.SnapshotMeta())
	}
	return result
}

// ---- persistence ----

func (p *Pool) taskFile(id string) string {
	return filepath.Join(p.storeDir, id+".json")
}

func (p *Pool) readTaskSnapshot(id string) (Task, error) {
	data, err := os.ReadFile(p.taskFile(id))
	if err != nil {
		return Task{}, err
	}
	var snap Task
	if err := json.Unmarshal(data, &snap); err != nil {
		return Task{}, err
	}
	return snap, nil
}

func (p *Pool) persistTask(t *Task) {
	if err := os.MkdirAll(p.storeDir, 0755); err != nil {
		log.Printf("persist mkdir error: %v", err)
		return
	}
	snap := t.Snapshot()
	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		log.Printf("persist marshal error: %v", err)
		return
	}
	if err := os.WriteFile(p.taskFile(t.ID), data, 0644); err != nil {
		log.Printf("persist write error: %v", err)
		return
	}

	// Completed task logs stay on disk and are loaded on demand by the API.
	if isTerminalStatus(snap.Status) {
		t.mu.Lock()
		if isTerminalStatus(t.Status) {
			t.Logs = nil
		}
		t.mu.Unlock()
	}
}

func (p *Pool) loadPersistedTasks() {
	entries, err := os.ReadDir(p.storeDir)
	if err != nil {
		return
	}
	pendingTasks := []*Task{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(p.storeDir, e.Name()))
		if err != nil {
			continue
		}
		var t Task
		if err := json.Unmarshal(data, &t); err != nil {
			continue
		}
		p.tasks[t.ID] = &t
		if t.Status == StatusPending || t.Status == StatusRunning {
			// Tasks that were running when server crashed are re-queued
			t.Status = StatusPending
			t.Logs = append(t.Logs, "[restart] re-queued after server restart")
			pendingTasks = append(pendingTasks, &t)
		} else if isTerminalStatus(t.Status) {
			// Completed task logs remain available on disk and do not need to sit in RAM.
			t.Logs = nil
		}
	}
	log.Printf("Loaded %d persisted tasks, re-queuing %d pending", len(p.tasks), len(pendingTasks))
	for _, t := range pendingTasks {
		p.queue <- t
	}
}

// ---- workers ----

func (p *Pool) runWorker(id int) {
	defer p.wg.Done()
	log.Printf("[worker-%d] started", id)
	for {
		select {
		case <-p.stopCh:
			log.Printf("[worker-%d] stopped", id)
			return
		case task := <-p.queue:
			p.processTask(id, task)
		}
	}
}

func (p *Pool) processTask(workerID int, t *Task) {
	var ctx context.Context
	var cancel context.CancelFunc
	if p.taskTimeout > 0 {
		ctx, cancel = context.WithTimeout(context.Background(), p.taskTimeout)
	} else {
		ctx, cancel = context.WithCancel(context.Background())
	}
	p.cancelMu.Lock()
	p.cancelFuncs[t.ID] = cancel
	p.cancelMu.Unlock()
	defer func() {
		cancel()
		p.cancelMu.Lock()
		delete(p.cancelFuncs, t.ID)
		p.cancelMu.Unlock()
	}()

	now := time.Now()
	t.mu.Lock()
	t.Status = StatusRunning
	t.StartedAt = &now
	t.mu.Unlock()
	p.persistTask(t)

	timeoutDesc := "no timeout"
	if p.taskTimeout > 0 {
		timeoutDesc = p.taskTimeout.String()
	}
	t.appendLog(fmt.Sprintf("━━━ Task %s  worker-%d ━━━", t.ID[:8], workerID))
	t.appendLog(fmt.Sprintf("  env:     %s", t.EnvName))
	t.appendLog(fmt.Sprintf("  version: %s", t.Version))
	t.appendLog(fmt.Sprintf("  source:  %s", t.USSUrl))
	t.appendLog(fmt.Sprintf("  started: %s  timeout: %s", now.Format("2006-01-02 15:04:05"), timeoutDesc))
	if t.PrepareSandboxTemplate {
		t.appendLog("  sandbox template preparation: enabled")
	}

	buildDir := filepath.Join(p.workDir, t.ID)
	absDir, err := filepath.Abs(buildDir)
	if err != nil {
		absDir = buildDir
	}
	if err := p.prepareBuildDir(absDir); err != nil {
		p.failTask(t, fmt.Sprintf("prepare build dir failed: %v", err))
		return
	}
	t.appendLog(fmt.Sprintf("  build dir: %s", absDir))
	defer func() {
		p.cleanupBuildDir(t, absDir)
		p.cleanupDockerArtifacts(t)
		p.persistTask(t)
	}()

	totalSteps := 2
	if t.PrepareSandboxTemplate {
		totalSteps = 4
	}

	// Step 1: download
	t.appendLog("")
	t.appendLog(fmt.Sprintf("─── Step 1/%d: Download source ───", totalSteps))
	if err := p.downloadViaEnvhub(ctx, t, t.USSUrl, absDir); err != nil {
		if ctx.Err() != nil {
			p.failTask(t, fmt.Sprintf("download %s: %v", ctx.Err(), err))
		} else {
			p.failTask(t, fmt.Sprintf("download failed: %v", err))
		}
		return
	}
	t.appendLog("  Download complete.")

	// Step 2: aenv build --push
	t.appendLog("")
	t.appendLog(fmt.Sprintf("─── Step 2/%d: aenv build --push ───", totalSteps))
	p.persistTask(t)
	buildWorkDir, err := runAenvBuild(ctx, t, absDir)
	if err != nil {
		if ctx.Err() != nil {
			p.failTask(t, fmt.Sprintf("build %s: %v", ctx.Err(), err))
		} else {
			p.failTask(t, fmt.Sprintf("aenv build failed: %v", err))
		}
		return
	}

	if t.PrepareSandboxTemplate {
		t.appendLog("")
		t.appendLog("─── Step 3/4: Sign built image ───")
		env, image, err := p.signBuiltImage(ctx, t, buildWorkDir)
		if err != nil {
			p.failTask(t, fmt.Sprintf("image signing failed: %v", err))
			return
		}

		t.appendLog("")
		t.appendLog("─── Step 4/4: Prepare sandbox template ───")
		if err := p.ensureAutoSandboxTemplate(ctx, t, env, image); err != nil {
			p.failTask(t, fmt.Sprintf("sandbox template preparation failed: %v", err))
			return
		}
	}

	fin := time.Now()
	t.mu.Lock()
	t.Status = StatusSuccess
	t.FinishedAt = &fin
	t.mu.Unlock()
	elapsed := fin.Sub(now).Round(time.Second)
	t.appendLog("")
	t.appendLog(fmt.Sprintf("━━━ Build succeeded  elapsed: %s ━━━", elapsed))
	p.persistTask(t)
}

func (p *Pool) failTask(t *Task, msg string) {
	fin := time.Now()
	t.mu.Lock()
	t.Status = StatusFailed
	t.Error = msg
	t.FinishedAt = &fin
	t.mu.Unlock()
	t.appendLog("")
	t.appendLog("━━━ Build failed ━━━")
	t.appendLog("  " + msg)
	p.persistTask(t)
}

func (p *Pool) validateBuildDir(absDir string) error {
	if absDir == "" {
		return fmt.Errorf("empty build dir")
	}

	workRoot, err := filepath.Abs(p.workDir)
	if err != nil {
		return fmt.Errorf("resolve work dir: %w", err)
	}

	rel, err := filepath.Rel(workRoot, absDir)
	if err != nil {
		return fmt.Errorf("resolve relative build dir: %w", err)
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return fmt.Errorf("refusing to touch path outside work dir: %s", absDir)
	}
	return nil
}

func (p *Pool) prepareBuildDir(absDir string) error {
	if err := p.validateBuildDir(absDir); err != nil {
		return err
	}
	if err := os.RemoveAll(absDir); err != nil {
		return fmt.Errorf("remove stale build dir: %w", err)
	}
	if err := os.MkdirAll(absDir, 0755); err != nil {
		return fmt.Errorf("create build dir: %w", err)
	}
	return nil
}

func (p *Pool) cleanupBuildDir(t *Task, absDir string) {
	if err := p.validateBuildDir(absDir); err != nil {
		t.appendLog(fmt.Sprintf("  [warn] skipped workspace cleanup: %v", err))
		return
	}
	if err := os.RemoveAll(absDir); err != nil {
		t.appendLog(fmt.Sprintf("  [warn] workspace cleanup failed: %v", err))
		return
	}
	t.appendLog(fmt.Sprintf("  Workspace cleaned: %s", absDir))
}

func (p *Pool) cleanupDockerArtifacts(t *Task) {
	if t != nil {
		t.appendLog("")
		t.appendLog("─── Maintenance: docker system prune ───")
	}
	if err := p.runDockerSystemPrune(t); err != nil && t != nil {
		t.appendLog(fmt.Sprintf("  [warn] docker system prune failed: %v", err))
	}
}

func (p *Pool) runDockerSystemPrune(t *Task) error {
	p.gcMu.Lock()
	defer p.gcMu.Unlock()

	cmd := exec.Command("docker", "system", "prune", "-af", "--volumes")
	output, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(output))
	if t != nil {
		if text == "" {
			t.appendLog("  Docker cleanup finished.")
		} else {
			for _, line := range strings.Split(truncate(text, 600), "\n") {
				t.appendLog("  " + line)
			}
		}
	} else if text != "" {
		log.Printf("docker prune: %s", truncate(text, 600))
	} else {
		log.Printf("docker prune: cleanup finished")
	}
	if err != nil {
		return err
	}
	return nil
}

// ---- USS download via envhub pipeline API ----

// treeNode mirrors the envhub pipeline tree response node.
type treeNode struct {
	Name     string     `json:"name"`
	Path     string     `json:"path"`
	Type     string     `json:"type"` // "file" or "dir"
	Children []treeNode `json:"children,omitempty"`
}

type treeResponse struct {
	Code int `json:"code"`
	Data struct {
		S3Path string     `json:"s3_path"`
		Tree   []treeNode `json:"tree"`
	} `json:"data"`
}
type fileResponse struct {
	Code int `json:"code"`
	Data struct {
		FilePath string `json:"file_path"`
		Content  string `json:"content"`
	} `json:"data"`
}

// envhubGet performs a GET request to envhub, attaching X-Api-Key when configured.
func (p *Pool) envhubGet(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if p.pipelineAPIKey != "" {
		req.Header.Set("X-Api-Key", p.pipelineAPIKey)
	}
	return http.DefaultClient.Do(req)
}

func (p *Pool) downloadViaEnvhub(ctx context.Context, t *Task, s3Path, destDir string) error {
	if p.envhubBase == "" {
		return downloadHTTP(ctx, t, s3Path, destDir)
	}

	apiURL := fmt.Sprintf("%s/pipeline/tree?s3_path=%s&path=&max_depth=20",
		p.envhubBase,
		url.QueryEscape(s3Path),
	)
	t.appendLog("  Fetching file tree ...")
	resp, err := p.envhubGet(ctx, apiURL)
	if err != nil {
		return fmt.Errorf("tree API request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("tree API read body failed: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.appendLog(fmt.Sprintf("  [error] tree API HTTP %d: %s", resp.StatusCode, truncate(string(body), 400)))
		return fmt.Errorf("tree API returned HTTP %d", resp.StatusCode)
	}

	var tr treeResponse
	if err := json.Unmarshal(body, &tr); err != nil {
		t.appendLog(fmt.Sprintf("  [error] unexpected response: %s", truncate(string(body), 400)))
		return fmt.Errorf("tree API decode error: %w", err)
	}

	t.appendLog(fmt.Sprintf("  File tree: %s", describeNodes(tr.Data.Tree)))
	t.appendLog(fmt.Sprintf("  Downloading %d items ...", countFiles(tr.Data.Tree)))
	return p.downloadNodes(ctx, t, s3Path, tr.Data.Tree, destDir)
}

func countFiles(nodes []treeNode) int {
	n := 0
	for _, node := range nodes {
		if node.Type == "folder" || node.Type == "dir" {
			n += countFiles(node.Children)
		} else {
			n++
		}
	}
	return n
}

func describeNodes(nodes []treeNode) string {
	parts := make([]string, 0, len(nodes))
	for _, n := range nodes {
		parts = append(parts, fmt.Sprintf("%s(%s)", n.Path, n.Type))
	}
	return strings.Join(parts, ", ")
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func (p *Pool) downloadNodes(ctx context.Context, t *Task, s3Path string, nodes []treeNode, destDir string) error {
	for _, node := range nodes {
		localPath := filepath.Join(destDir, filepath.FromSlash(node.Path))
		if node.Type == "folder" || node.Type == "dir" {
			if err := os.MkdirAll(localPath, 0755); err != nil {
				return err
			}
			if err := p.downloadNodes(ctx, t, s3Path, node.Children, destDir); err != nil {
				return err
			}
		} else {
			if err := os.MkdirAll(filepath.Dir(localPath), 0755); err != nil {
				return err
			}
			if err := p.downloadFile(ctx, t, s3Path, node.Path, localPath); err != nil {
				return err
			}
		}
	}
	return nil
}

func (p *Pool) downloadFile(ctx context.Context, t *Task, s3Path, filePath, localPath string) error {
	apiURL := fmt.Sprintf("%s/pipeline/file?s3_path=%s&file_path=%s",
		p.envhubBase,
		url.QueryEscape(s3Path),
		url.QueryEscape(filePath),
	)
	t.appendLog(fmt.Sprintf("  + %s", filePath))
	resp, err := p.envhubGet(ctx, apiURL)
	if err != nil {
		return fmt.Errorf("file API request failed for %s: %w", filePath, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("file API read body failed for %s: %w", filePath, err)
	}
	if resp.StatusCode != http.StatusOK {
		snippet := truncate(string(body), 300)
		t.appendLog(fmt.Sprintf("[stderr] file API HTTP %d for %s: %s", resp.StatusCode, filePath, snippet))
		return fmt.Errorf("file API returned HTTP %d for %s", resp.StatusCode, filePath)
	}

	var fr fileResponse
	if err := json.Unmarshal(body, &fr); err != nil {
		snippet := truncate(string(body), 300)
		t.appendLog(fmt.Sprintf("[stderr] file API non-JSON response for %s: %s", filePath, snippet))
		return fmt.Errorf("file API decode error for %s: %w", filePath, err)
	}

	if err := os.WriteFile(localPath, []byte(fr.Data.Content), 0644); err != nil {
		return fmt.Errorf("write file %s: %w", localPath, err)
	}
	return nil
}

// fallback: direct HTTP download + extract
func downloadHTTP(ctx context.Context, t *Task, rawURL, destDir string) error {
	archivePath := filepath.Join(destDir, "source.tar.gz")
	curlCmd := exec.CommandContext(ctx, "curl", "-fsSL", "-o", archivePath, rawURL)
	if err := streamCommand(t, curlCmd); err != nil {
		return err
	}
	tarCmd := exec.CommandContext(ctx, "tar", "-xzf", archivePath, "-C", destDir)
	if err := streamCommand(t, tarCmd); err != nil {
		zipCmd := exec.CommandContext(ctx, "unzip", "-o", archivePath, "-d", destDir)
		if err2 := streamCommand(t, zipCmd); err2 != nil {
			return fmt.Errorf("extract failed: tar: %v, zip: %v", err, err2)
		}
	}
	os.Remove(archivePath)
	return nil
}

// ---- aenv build ----

func runAenvBuild(ctx context.Context, t *Task, buildDir string) (string, error) {
	entries, err := os.ReadDir(buildDir)
	if err != nil {
		return "", err
	}
	workDir := buildDir
	if len(entries) == 1 && entries[0].IsDir() {
		workDir = filepath.Join(buildDir, entries[0].Name())
		t.appendLog(fmt.Sprintf("  Using sub-directory: %s", entries[0].Name()))
	}
	t.appendLog(fmt.Sprintf("  Work dir: %s", workDir))
	t.appendLog(fmt.Sprintf("  Running: aenv build --push --remove-after-push --type local -w %s", workDir))
	cmd := exec.CommandContext(ctx, "aenv", "build", "--push", "--remove-after-push", "--type", "local", "-w", workDir)
	cmd.Dir = workDir
	return workDir, streamCommand(t, cmd)
}

func streamCommand(t *Task, cmd *exec.Cmd) error {
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	var wg sync.WaitGroup
	scanStream := func(r io.Reader, prefix string) {
		defer wg.Done()
		scanner := bufio.NewScanner(r)
		for scanner.Scan() {
			line := scanner.Text()
			if prefix != "" {
				line = prefix + line
			}
			t.appendLog(line)
		}
	}
	wg.Add(2)
	go scanStream(stdout, "")
	go scanStream(stderr, "[stderr] ")
	wg.Wait()
	return cmd.Wait()
}
