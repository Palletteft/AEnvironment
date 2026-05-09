package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"build_bot/worker"
)

type Server struct {
	pool *worker.Pool
	port int
	mux  *http.ServeMux
}

func NewServer(pool *worker.Pool, port int) *Server {
	s := &Server{pool: pool, port: port, mux: http.NewServeMux()}
	s.mux.HandleFunc("/api/trigger", s.handleTrigger)
	s.mux.HandleFunc("/api/tasks", s.handleListTasks)
	s.mux.HandleFunc("/api/tasks/", s.handleGetTask)
	s.mux.HandleFunc("/", s.handleUI)
	return s
}

func (s *Server) Start() error {
	addr := fmt.Sprintf(":%d", s.port)
	return http.ListenAndServe(addr, s.mux)
}

type TriggerRequest struct {
	EnvName                string `json:"env_name"`
	Version                string `json:"version"`
	USSUrl                 string `json:"uss_url"`
	PrepareSandboxTemplate bool   `json:"prepare_sandbox_template,omitempty"`
}

type TriggerResponse struct {
	TaskID  string `json:"task_id"`
	Message string `json:"message"`
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func (s *Server) handleTrigger(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST only"})
		return
	}
	var req TriggerRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON: " + err.Error()})
		return
	}
	if req.EnvName == "" || req.Version == "" || req.USSUrl == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "env_name, version, uss_url are required"})
		return
	}
	task, created, err := s.pool.Submit(req.EnvName, req.Version, req.USSUrl, worker.SubmitOptions{
		PrepareSandboxTemplate: req.PrepareSandboxTemplate,
	})
	if err != nil {
		code := http.StatusInternalServerError
		if errors.Is(err, worker.ErrDiskHardLimit) {
			code = http.StatusInsufficientStorage
		}
		writeJSON(w, code, map[string]string{"error": err.Error()})
		return
	}
	message := "build task queued"
	if !created {
		message = "build task already pending or running"
	}
	writeJSON(w, http.StatusAccepted, TriggerResponse{
		TaskID:  task.ID,
		Message: message,
	})
}

type statusCounts struct {
	Pending int `json:"pending"`
	Running int `json:"running"`
	Success int `json:"success"`
	Failed  int `json:"failed"`
}

type listTasksResponse struct {
	Tasks      []worker.Task `json:"tasks"`
	Total      int           `json:"total"`
	Page       int           `json:"page"`
	Limit      int           `json:"limit"`
	TotalPages int           `json:"total_pages"`
	Counts     statusCounts  `json:"counts"`
}

func (s *Server) handleListTasks(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET only"})
		return
	}

	q := r.URL.Query()

	// ?status=running,pending  (comma-separated, optional)
	statusFilter := map[string]bool{}
	if raw := q.Get("status"); raw != "" {
		for _, s := range strings.Split(raw, ",") {
			statusFilter[strings.TrimSpace(s)] = true
		}
	}

	// ?page=1&limit=20
	page, limit := 1, 20
	if v := q.Get("page"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			page = n
		}
	}
	if v := q.Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}

	all := s.pool.ListTasks()
	sort.Slice(all, func(i, j int) bool {
		return all[i].CreatedAt.After(all[j].CreatedAt)
	})

	// apply status filter
	filtered := all
	if len(statusFilter) > 0 {
		filtered = all[:0]
		for _, t := range all {
			if statusFilter[string(t.Status)] {
				filtered = append(filtered, t)
			}
		}
	}

	// always count over the full unfiltered set so stats reflect global state
	var counts statusCounts
	for _, t := range all {
		switch t.Status {
		case worker.StatusPending:
			counts.Pending++
		case worker.StatusRunning:
			counts.Running++
		case worker.StatusSuccess:
			counts.Success++
		case worker.StatusFailed:
			counts.Failed++
		}
	}

	total := len(filtered)
	totalPages := (total + limit - 1) / limit
	if totalPages == 0 {
		totalPages = 1
	}

	start := (page - 1) * limit
	end := start + limit
	if start > total {
		start = total
	}
	if end > total {
		end = total
	}

	writeJSON(w, http.StatusOK, listTasksResponse{
		Tasks:      filtered[start:end],
		Total:      total,
		Page:       page,
		Limit:      limit,
		TotalPages: totalPages,
		Counts:     counts,
	})
}

func (s *Server) handleGetTask(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET only"})
		return
	}
	suffix := r.URL.Path[len("/api/tasks/"):]
	if suffix == "" {
		s.handleListTasks(w, r)
		return
	}
	// Route /api/tasks/<id>/stream → SSE
	if strings.HasSuffix(suffix, "/stream") {
		id := strings.TrimSuffix(suffix, "/stream")
		s.handleTaskStream(w, r, id)
		return
	}
	// Route /api/tasks/<id>/logs → full logs only (lightweight, proxy-friendly)
	if strings.HasSuffix(suffix, "/logs") {
		id := strings.TrimSuffix(suffix, "/logs")
		s.handleTaskLogs(w, r, id)
		return
	}
	snap, ok := s.pool.GetTaskSnapshot(suffix)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "task not found"})
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

// handleTaskLogs returns the full log lines and current status for a task.
// Unlike /stream (SSE), this is a plain JSON response that works through any proxy.
// Response: { "id": "...", "status": "...", "logs": ["line1", "line2", ...], "log_count": N }
// Supports ?offset=N to return only logs[N:] for incremental polling.
func (s *Server) handleTaskLogs(w http.ResponseWriter, r *http.Request, id string) {
	snap, ok := s.pool.GetTaskSnapshot(id)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "task not found"})
		return
	}

	offset := 0
	if v := r.URL.Query().Get("offset"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			offset = n
		}
	}
	logs := snap.Logs
	if offset > len(logs) {
		offset = len(logs)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"id":        snap.ID,
		"status":    snap.Status,
		"logs":      logs[offset:],
		"log_count": len(logs),
	})
}

// handleTaskStream streams task logs as Server-Sent Events.
// Each SSE event has:
//
//	event: log      → data: <one log line>
//	event: status   → data: pending|running|success|failed
//	event: done     → signals terminal state, client should close
func (s *Server) handleTaskStream(w http.ResponseWriter, r *http.Request, id string) {
	if _, ok := s.pool.GetTask(id); !ok {
		http.Error(w, "task not found", http.StatusNotFound)
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("Access-Control-Allow-Origin", "*")

	sent := 0
	sendEvent := func(event, data string) {
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
		flusher.Flush()
	}

	for {
		snap, ok := s.pool.GetTaskSnapshot(id)
		if !ok {
			http.Error(w, "task not found", http.StatusNotFound)
			return
		}

		// Send any new log lines
		for ; sent < len(snap.Logs); sent++ {
			sendEvent("log", snap.Logs[sent])
		}

		// Send current status
		sendEvent("status", string(snap.Status))

		// Terminal states: flush remaining logs then close
		if snap.Status == worker.StatusSuccess || snap.Status == worker.StatusFailed {
			sendEvent("done", string(snap.Status))
			return
		}

		select {
		case <-r.Context().Done():
			return
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func (s *Server) handleUI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, uiHTML)
}

var uiHTML = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<title>Build Bot</title>
<link rel="preconnect" href="https://fonts.googleapis.com">
<link href="https://fonts.googleapis.com/css2?family=Inter:wght@300;400;500;600;700&display=swap" rel="stylesheet">
<style>
  :root {
    --color-bg: #f4f6f9;
    --color-surface: #ffffff;
    --color-surface-hover: #f8fafc;
    --color-border: #e2e8f0;
    --color-border-light: #f1f5f9;
    --color-text-primary: #0f172a;
    --color-text-secondary: #475569;
    --color-text-muted: #94a3b8;
    --color-accent: #3b82f6;
    --color-accent-hover: #2563eb;
    --color-accent-subtle: #eff6ff;
    --color-accent-border: #bfdbfe;
    --color-green: #10b981;
    --color-green-hover: #059669;
    --color-green-subtle: #ecfdf5;
    --color-amber: #f59e0b;
    --color-amber-subtle: #fffbeb;
    --color-red: #ef4444;
    --color-red-subtle: #fef2f2;
    --radius-sm: 6px;
    --radius-md: 8px;
    --radius-lg: 12px;
    --shadow-sm: 0 1px 3px rgba(0,0,0,0.06), 0 1px 2px rgba(0,0,0,0.04);
    --shadow-md: 0 4px 12px rgba(0,0,0,0.08), 0 2px 4px rgba(0,0,0,0.04);
    --shadow-lg: 0 10px 28px rgba(0,0,0,0.10), 0 4px 8px rgba(0,0,0,0.04);
    --shadow-xl: 0 20px 48px rgba(0,0,0,0.12), 0 8px 16px rgba(0,0,0,0.06);
    --transition-base: 0.18s ease;
  }
  * { box-sizing: border-box; margin: 0; padding: 0; }
  body { font-family: 'Inter', -apple-system, BlinkMacSystemFont, sans-serif; background: var(--color-bg); color: var(--color-text-primary); min-height: 100vh; font-size: 14px; }

  /* Header */
  header {
    background: var(--color-surface);
    border-bottom: 1px solid var(--color-border);
    padding: 0 32px;
    height: 56px;
    display: flex;
    align-items: center;
    gap: 16px;
    box-shadow: var(--shadow-sm);
    position: sticky;
    top: 0;
    z-index: 50;
  }
  .header-icon {
    width: 32px; height: 32px;
    background: linear-gradient(135deg, var(--color-accent), var(--color-accent-hover));
    border-radius: var(--radius-sm);
    display: flex; align-items: center; justify-content: center;
    font-size: 16px; color: #fff; font-weight: 700;
  }
  header h1 { font-size: 15px; font-weight: 600; color: var(--color-text-primary); }
  .header-badge {
    background: var(--color-accent-subtle);
    border: 1px solid var(--color-accent-border);
    color: var(--color-accent);
    font-size: 11px; font-weight: 500;
    padding: 2px 8px; border-radius: 10px;
  }
  .header-spacer { flex: 1; }
  .header-stats { display: flex; gap: 20px; }
  .stat-item { text-align: right; }
  .stat-num { font-size: 16px; font-weight: 700; color: var(--color-text-primary); }
  .stat-label { font-size: 10.5px; color: var(--color-text-muted); text-transform: uppercase; letter-spacing: 0.4px; }

  /* Layout */
  .container { max-width: 1200px; margin: 0 auto; padding: 28px 32px; }

  /* Card */
  .card {
    background: var(--color-surface);
    border: 1px solid var(--color-border);
    border-radius: var(--radius-lg);
    box-shadow: var(--shadow-sm);
    margin-bottom: 24px;
  }
  .card-header {
    padding: 16px 20px;
    border-bottom: 1px solid var(--color-border-light);
    display: flex; align-items: center; justify-content: space-between;
  }
  .card-title { font-size: 13.5px; font-weight: 600; color: var(--color-text-primary); }
  .card-body { padding: 20px; }

  /* Form */
  .form-grid { display: grid; grid-template-columns: 1fr 160px 2fr; gap: 12px; margin-bottom: 16px; }
  .form-group label {
    display: block; font-size: 11.5px; font-weight: 500;
    color: var(--color-text-secondary); text-transform: uppercase;
    letter-spacing: 0.4px; margin-bottom: 6px;
  }
  .form-group input {
    width: 100%;
    background: var(--color-surface);
    border: 1px solid var(--color-border);
    color: var(--color-text-primary);
    padding: 8px 12px;
    border-radius: var(--radius-sm);
    font-family: inherit; font-size: 13.5px;
    outline: none;
    transition: border-color var(--transition-base), box-shadow var(--transition-base);
  }
  .form-group input:focus {
    border-color: var(--color-accent);
    box-shadow: 0 0 0 3px rgba(59,130,246,0.1);
  }
  .form-group input::placeholder { color: var(--color-text-muted); }
  .form-actions { display: flex; align-items: center; gap: 12px; }
  .btn-primary {
    background: linear-gradient(135deg, var(--color-green) 0%, var(--color-green-hover) 100%);
    color: #fff; border: none;
    padding: 9px 24px; border-radius: var(--radius-sm);
    cursor: pointer; font-family: inherit; font-size: 13.5px; font-weight: 600;
    box-shadow: 0 1px 4px rgba(16,185,129,0.3);
    transition: all var(--transition-base);
  }
  .btn-primary:hover { transform: translateY(-1px); box-shadow: 0 4px 12px rgba(16,185,129,0.35); }
  .btn-primary:disabled { background: #cbd5e1; box-shadow: none; cursor: not-allowed; transform: none; color: #94a3b8; }
  .btn-secondary {
    background: var(--color-surface-hover); border: 1px solid var(--color-border);
    color: var(--color-text-secondary);
    padding: 7px 16px; border-radius: var(--radius-sm);
    cursor: pointer; font-family: inherit; font-size: 13px; font-weight: 500;
    transition: all var(--transition-base);
  }
  .btn-secondary:hover { border-color: var(--color-accent); color: var(--color-accent); }
  .toast {
    display: none; padding: 8px 14px; border-radius: var(--radius-sm);
    font-size: 13px; font-weight: 500;
  }
  .toast.success { background: var(--color-green-subtle); border: 1px solid #a7f3d0; color: #065f46; display: block; }
  .toast.error   { background: var(--color-red-subtle); border: 1px solid #fca5a5; color: #991b1b; display: block; }

  /* Table */
  .task-table { width: 100%; border-collapse: collapse; }
  .task-table th {
    text-align: left; font-size: 11px; font-weight: 600;
    text-transform: uppercase; letter-spacing: 0.4px;
    color: var(--color-text-muted);
    padding: 10px 16px;
    background: var(--color-surface-hover);
    border-bottom: 1px solid var(--color-border);
  }
  .task-table th:first-child { border-radius: var(--radius-sm) 0 0 0; }
  .task-table th:last-child  { border-radius: 0 var(--radius-sm) 0 0; }
  .task-table td {
    padding: 11px 16px;
    border-bottom: 1px solid var(--color-border-light);
    font-size: 13px; vertical-align: middle;
  }
  .task-table tr:last-child td { border-bottom: none; }
  .task-table tr:hover td { background: var(--color-surface-hover); }
  .task-table .col-env { font-weight: 500; color: var(--color-text-primary); }
  .task-table .col-id  { font-family: 'SF Mono', 'Fira Code', monospace; font-size: 11.5px; color: var(--color-text-muted); }

  /* Status */
  .status-dot {
    display: inline-flex; align-items: center; gap: 6px;
    font-size: 12.5px; font-weight: 500;
  }
  .status-dot::before {
    content: ''; display: inline-block;
    width: 7px; height: 7px; border-radius: 50%;
    flex-shrink: 0;
  }
  .status-pending::before  { background: var(--color-amber); }
  .status-running::before  { background: var(--color-accent); animation: pulse 1.5s infinite; }
  .status-success::before  { background: var(--color-green); }
  .status-failed::before   { background: var(--color-red); }
  .status-pending  { color: #92400e; }
  .status-running  { color: #1d4ed8; }
  .status-success  { color: #065f46; }
  .status-failed   { color: #991b1b; }
  @keyframes pulse {
    0%, 100% { opacity: 1; transform: scale(1); }
    50% { opacity: 0.5; transform: scale(1.3); }
  }

  /* Version tag */
  .version-tag {
    background: var(--color-accent-subtle);
    border: 1px solid var(--color-accent-border);
    color: var(--color-accent);
    font-size: 11.5px; font-weight: 500;
    padding: 1px 8px; border-radius: 10px;
    font-family: 'SF Mono', 'Fira Code', monospace;
  }

  /* Log button */
  .btn-log {
    background: transparent; border: 1px solid var(--color-border);
    color: var(--color-accent);
    padding: 3px 10px; border-radius: var(--radius-sm);
    cursor: pointer; font-family: inherit; font-size: 12px; font-weight: 500;
    transition: all var(--transition-base);
  }
  .btn-log:hover { background: var(--color-accent-subtle); border-color: var(--color-accent-border); }

  /* Empty state */
  .empty-state {
    text-align: center; padding: 56px 0;
    color: var(--color-text-muted); font-size: 13.5px;
  }
  .empty-state-icon { font-size: 32px; margin-bottom: 12px; opacity: 0.4; }

  /* Modal */
  .modal-overlay {
    display: none; position: fixed; inset: 0;
    background: rgba(15,23,42,0.55); backdrop-filter: blur(4px);
    z-index: 100; justify-content: center; align-items: center;
  }
  .modal-overlay.open { display: flex; }
  .modal {
    background: var(--color-surface);
    border: 1px solid var(--color-border);
    border-radius: var(--radius-lg);
    box-shadow: var(--shadow-xl);
    width: 820px; max-width: 95vw; max-height: 82vh;
    display: flex; flex-direction: column;
    animation: fadeUp 0.18s ease;
  }
  @keyframes fadeUp {
    from { opacity: 0; transform: translateY(12px); }
    to   { opacity: 1; transform: translateY(0); }
  }
  .modal-header {
    padding: 14px 20px;
    border-bottom: 1px solid var(--color-border);
    display: flex; align-items: center; justify-content: space-between;
  }
  .modal-title { font-size: 13.5px; font-weight: 600; color: var(--color-text-primary); }
  .modal-meta  { font-size: 12px; color: var(--color-text-muted); margin-top: 2px; }
  .btn-close {
    background: var(--color-surface-hover); border: 1px solid var(--color-border);
    color: var(--color-text-muted); width: 28px; height: 28px;
    border-radius: var(--radius-sm); cursor: pointer; font-size: 14px; line-height: 1;
    transition: all var(--transition-base);
  }
  .btn-close:hover { color: var(--color-text-primary); border-color: #cbd5e1; }
  .modal-log-body {
    padding: 0; overflow-y: auto; flex: 1;
    background: #0f172a; border-radius: 0 0 var(--radius-lg) var(--radius-lg);
  }
  .log-lines {
    padding: 14px 0 14px 0;
    font-family: 'SF Mono', 'Fira Code', 'Consolas', monospace;
    font-size: 12.5px; line-height: 1;
  }
  .log-line {
    display: block;
    padding: 1.5px 20px;
    white-space: pre-wrap;
    word-break: break-all;
    color: #cbd5e1;
    min-height: 1.1em;
  }
  .log-line:hover { background: rgba(255,255,255,0.03); }
  .log-line-sep {
    color: #475569; font-weight: 600;
    padding-top: 8px; padding-bottom: 2px;
  }
  .log-line-header {
    color: #f1f5f9; font-weight: 700;
    background: rgba(255,255,255,0.04);
    padding-top: 5px; padding-bottom: 5px;
    margin-bottom: 2px;
  }
  .log-line-err  { color: #fca5a5; }
  .log-line-ok   { color: #6ee7b7; font-weight: 600; }
  .log-line-file { color: #a5f3fc; }
  .log-line-cmd  { color: #c4b5fd; }

  /* Refresh hint */
  .refresh-hint { font-size: 11.5px; color: var(--color-text-muted); }
</style>
</head>
<body>
<header>
  <div class="header-icon">B</div>
  <h1>Build Bot</h1>
  <span class="header-badge">aenv builder</span>
  <div class="header-spacer"></div>
  <div class="header-stats" id="headerStats"></div>
</header>

<div class="container">
  <div class="card">
    <div class="card-header">
      <span class="card-title">Trigger Build</span>
    </div>
    <div class="card-body">
      <div class="form-grid">
        <div class="form-group">
          <label>Env Name</label>
          <input id="envName" type="text" placeholder="e.g. arxiv-mcp">
        </div>
        <div class="form-group">
          <label>Version</label>
          <input id="version" type="text" placeholder="1.0.0">
        </div>
        <div class="form-group">
          <label>USS / S3 Path</label>
          <input id="ussUrl" type="text" placeholder="s3://bucket/path/to/env/  or  https://...">
        </div>
      </div>
      <div class="form-actions">
        <button class="btn-primary" id="btnTrigger" onclick="triggerBuild()">Trigger Build</button>
        <div class="toast" id="toast"></div>
      </div>
    </div>
  </div>

  <div class="card">
    <div class="card-header">
      <span class="card-title">Build Tasks</span>
      <div style="display:flex;align-items:center;gap:12px">
        <span class="refresh-hint" id="refreshHint">auto-refresh 5s</span>
        <button class="btn-secondary" onclick="loadTasks()">Refresh</button>
      </div>
    </div>
    <div id="tasksContainer"></div>
  </div>
</div>

<div class="modal-overlay" id="modalOverlay" onclick="closeModal(event)">
  <div class="modal">
    <div class="modal-header">
      <div>
        <div class="modal-title" id="modalTitle">Build Logs</div>
        <div class="modal-meta" id="modalMeta"></div>
      </div>
      <button class="btn-close" onclick="closeModalDirect()">x</button>
    </div>
    <div class="modal-log-body">
      <div class="log-lines" id="modalBody"><div class="log-line" style="color:#475569">Loading...</div></div>
    </div>
  </div>
</div>

<script>
async function triggerBuild() {
  const envName = document.getElementById('envName').value.trim();
  const version = document.getElementById('version').value.trim();
  const ussUrl  = document.getElementById('ussUrl').value.trim();
  const btn     = document.getElementById('btnTrigger');
  if (!envName || !version || !ussUrl) { showToast('error', 'All fields are required'); return; }
  btn.disabled = true;
  try {
    const resp = await fetch('/api/trigger', {
      method: 'POST', headers: {'Content-Type': 'application/json'},
      body: JSON.stringify({env_name: envName, version, uss_url: ussUrl})
    });
    const data = await resp.json();
    if (!resp.ok) throw new Error(data.error || 'unknown error');
    showToast('success', 'Queued: ' + data.task_id.substring(0,8) + '...');
    loadTasks();
  } catch(e) { showToast('error', e.message); }
  finally { btn.disabled = false; }
}

function showToast(type, msg) {
  const t = document.getElementById('toast');
  t.className = 'toast ' + type;
  t.textContent = msg;
  clearTimeout(t._timer);
  t._timer = setTimeout(() => { t.className = 'toast'; }, 5000);
}

async function loadTasks() {
  try {
    const resp = await fetch('/api/tasks');
    const tasks = await resp.json();
    renderTasks(tasks || []);
    renderHeaderStats(tasks || []);
  } catch(e) {}
}

function renderHeaderStats(tasks) {
  const counts = {running:0, success:0, failed:0, pending:0};
  for (const t of tasks) counts[t.status] = (counts[t.status]||0)+1;
  document.getElementById('headerStats').innerHTML =
    stat(counts.running, 'Running', '#3b82f6') +
    stat(counts.success, 'Success', '#10b981') +
    stat(counts.failed,  'Failed',  '#ef4444') +
    stat(counts.pending, 'Pending', '#f59e0b');
}

function stat(n, label, color) {
  return '<div class="stat-item"><div class="stat-num" style="color:'+color+'">'+n+'</div><div class="stat-label">'+label+'</div></div>';
}

function renderTasks(tasks) {
  const container = document.getElementById('tasksContainer');
  if (!tasks.length) {
    container.innerHTML = '<div class="empty-state"><div class="empty-state-icon">&#9634;</div>No build tasks yet. Trigger a build above.</div>';
    return;
  }
  let html = '<table class="task-table"><thead><tr><th>Status</th><th>Env Name</th><th>Version</th><th>Task ID</th><th>Created</th><th>Duration</th><th>Logs</th></tr></thead><tbody>';
  for (const t of tasks) {
    const dur = getDuration(t);
    html += '<tr>' +
      '<td><span class="status-dot status-'+t.status+'">'+t.status+'</span></td>' +
      '<td class="col-env">'+esc(t.env_name)+'</td>' +
      '<td><span class="version-tag">'+esc(t.version)+'</span></td>' +
      '<td class="col-id">'+t.id.substring(0,8)+'…</td>' +
      '<td style="color:var(--color-text-secondary)">'+formatTime(t.created_at)+'</td>' +
      '<td style="color:var(--color-text-secondary)">'+dur+'</td>' +
      '<td><button class="btn-log" onclick="showLogs(\''+t.id+'\',\''+esc(t.env_name)+'\',\''+esc(t.version)+'\')">View Logs</button></td>' +
      '</tr>';
  }
  html += '</tbody></table>';
  container.innerHTML = html;
}

function getDuration(t) {
  const start = t.started_at ? new Date(t.started_at) : null;
  const end   = t.finished_at ? new Date(t.finished_at) : (t.status==='running' ? new Date() : null);
  if (!start || !end) return '—';
  const sec = Math.floor((end-start)/1000);
  return sec < 60 ? sec+'s' : Math.floor(sec/60)+'m'+(sec%60)+'s';
}

function formatTime(ts) {
  if (!ts) return '—';
  return new Date(ts).toLocaleString('en-US',{month:'short',day:'numeric',hour:'2-digit',minute:'2-digit',second:'2-digit'});
}

function esc(s) {
  return String(s).replace(/&/g,'&amp;').replace(/</g,'&lt;').replace(/>/g,'&gt;').replace(/"/g,'&quot;');
}

async function showLogs(taskId, envName, version) {
  document.getElementById('modalTitle').textContent = envName + ' @ ' + version;
  document.getElementById('modalMeta').textContent = 'Task ' + taskId.substring(0,8) + '...';
  document.getElementById('modalOverlay').classList.add('open');
  document.getElementById('modalOverlay').dataset.taskId = taskId;
  await refreshLogs(taskId);
}

async function refreshLogs(taskId) {
  try {
    const resp = await fetch('/api/tasks/' + taskId);
    const t = await resp.json();
    const body = document.getElementById('modalBody');
    if (!t.logs || !t.logs.length) {
      body.innerHTML = '<span style="color:#64748b">No logs yet...</span>';
      return;
    }
    body.innerHTML = t.logs.map(l => {
      let cls = 'log-line';
      if (l === '') {
        return '<div class="log-line">&nbsp;</div>';
      } else if (l.startsWith('━━━')) {
        cls += ' log-line-header';
      } else if (l.startsWith('───')) {
        cls += ' log-line-sep';
      } else if (l.includes('[error]') || l.includes('ERROR') || l.includes('failed') || l.includes('Build failed')) {
        cls += ' log-line-err';
      } else if (l.includes('succeeded') || l.includes('Build succeeded') || l.includes('complete')) {
        cls += ' log-line-ok';
      } else if (l.trimStart().startsWith('+') || l.trimStart().startsWith('downloaded:')) {
        cls += ' log-line-file';
      } else if (l.includes('Running:') || l.includes('aenv build')) {
        cls += ' log-line-cmd';
      }
      return '<div class="'+cls+'">'+esc(l)+'</div>';
    }).join('');
    body.parentElement.scrollTop = body.parentElement.scrollHeight;
  } catch(e) {}
}

function closeModal(e) { if (e.target===document.getElementById('modalOverlay')) closeModalDirect(); }
function closeModalDirect() { document.getElementById('modalOverlay').classList.remove('open'); }

setInterval(() => {
  loadTasks();
  const ov = document.getElementById('modalOverlay');
  if (ov.classList.contains('open') && ov.dataset.taskId) refreshLogs(ov.dataset.taskId);
}, 5000);

loadTasks();
document.addEventListener('keydown', e => { if (e.key==='Escape') closeModalDirect(); });
</script>
</body>
</html>
`
