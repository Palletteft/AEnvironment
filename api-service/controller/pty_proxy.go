package controller

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"api-service/constants"
	log "api-service/logger"
	"api-service/service"

	sandbox "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go"
	"github.com/gin-gonic/gin"
)

// PTY proxy path constants.
const (
	PathPtyPrefix           = "/pty"
	ptyRetryAttempts        = 3
	ptyRetryBaseDelay       = 200 * time.Millisecond
	ptySSEHeartbeatInterval = 10 * time.Second
)

// ---------------------------------------------------------------------------
// Broadcaster: fans out PTY output from one gRPC source to N SSE subscribers
// ---------------------------------------------------------------------------

type ptyOutputEvent struct {
	eventType string // "pty", "stderr", "end", "error"
	data      string
	exitCode  int32
}

type ptyBroadcaster struct {
	mu     sync.Mutex
	subs   map[int64]chan ptyOutputEvent // nil after shutdown
	nextID int64
	cancel context.CancelFunc
}

func newPtyBroadcaster(cancel context.CancelFunc) *ptyBroadcaster {
	return &ptyBroadcaster{
		subs:   make(map[int64]chan ptyOutputEvent),
		cancel: cancel,
	}
}

func (b *ptyBroadcaster) subscribe() (int64, <-chan ptyOutputEvent, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.subs == nil {
		return 0, nil, false
	}
	id := b.nextID
	b.nextID++
	ch := make(chan ptyOutputEvent, 4096)
	b.subs[id] = ch
	return id, ch, true
}

func (b *ptyBroadcaster) unsubscribe(id int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.subs != nil {
		delete(b.subs, id)
	}
}

func (b *ptyBroadcaster) broadcast(evt ptyOutputEvent) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, ch := range b.subs {
		select {
		case ch <- evt:
		default:
		}
	}
}

func (b *ptyBroadcaster) shutdown() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, ch := range b.subs {
		close(ch)
	}
	b.subs = nil
}

// ---------------------------------------------------------------------------
// Pump goroutine: one per PTY, reads gRPC streams, broadcasts to subscribers
// ---------------------------------------------------------------------------

func (g *MCPGateway) ptyOutputPump(
	ctx context.Context,
	instanceID string,
	pid uint32,
	startStream *envdPtyStream,
	b *ptyBroadcaster,
	key string,
) {
	defer b.shutdown()
	defer g.ptyBroadcasters.Delete(key)

	onStdout := func(stdout string) {
		b.broadcast(ptyOutputEvent{eventType: "pty", data: stdout})
	}
	onStderr := func(stderr string) {
		b.broadcast(ptyOutputEvent{eventType: "stderr", data: stderr})
	}

	routeContext := g.sandboxRegistry.GetRouteContext(instanceID)
	if routeContext == nil {
		startStream.close()
		b.broadcast(ptyOutputEvent{eventType: "error", data: "sandbox route context not found: " + instanceID})
		return
	}
	connectRoute, err := resolveEnvdRoute(routeContext, "/process.Process/Connect")
	if err != nil {
		startStream.close()
		b.broadcast(ptyOutputEvent{eventType: "error", data: "failed to resolve envd route: " + err.Error()})
		return
	}

	// Phase 1: drain the envd Start stream returned by CreatePty.
	result, err := waitEnvdPtyStream(startStream, onStdout, onStderr, nil)
	startStream.close()
	if err == nil {
		if result != nil {
			b.broadcast(ptyOutputEvent{eventType: "end", exitCode: result.ExitCode})
		}
		return
	}
	if !isSandboxSDKRetryableStreamError(err) {
		log.Warnf("[pty-proxy] pid=%d Start stream error: %v", pid, err)
		b.broadcast(ptyOutputEvent{eventType: "error", data: err.Error()})
		return
	}
	log.Debugf("[pty-proxy] pid=%d Start stream closed with retryable error, switching to envd Connect: %v", pid, err)

	// Phase 2: transparent reconnection via envd Connect.
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		stream, err := openEnvdPtyConnectStream(ctx, connectRoute, pid)
		if err != nil {
			if isSandboxSDKRetryableStreamError(err) {
				log.Debugf("[pty-proxy] pid=%d envd connect retryable error, reconnecting: %v", pid, err)
				if !sleepWithContext(ctx, ptyRetryBaseDelay) {
					return
				}
				continue
			}
			log.Warnf("[pty-proxy] pid=%d envd Connect error: %v", pid, err)
			b.broadcast(ptyOutputEvent{eventType: "error", data: err.Error()})
			return
		}

		result, err := waitEnvdPtyStream(stream, onStdout, onStderr, nil)
		stream.close()
		if err != nil {
			if isSandboxSDKRetryableStreamError(err) {
				log.Debugf("[pty-proxy] pid=%d stream retryable error, reconnecting: %v", pid, err)
				if !sleepWithContext(ctx, ptyRetryBaseDelay) {
					return
				}
				continue
			}
			log.Warnf("[pty-proxy] pid=%d Wait error: %v", pid, err)
			b.broadcast(ptyOutputEvent{eventType: "error", data: err.Error()})
			return
		}

		if result != nil {
			b.broadcast(ptyOutputEvent{eventType: "end", exitCode: result.ExitCode})
		}
		return
	}
}

// ---------------------------------------------------------------------------
// Route dispatcher
// ---------------------------------------------------------------------------

func (g *MCPGateway) handlePtyRoutes(c *gin.Context, path string) bool {
	if !strings.HasPrefix(path, PathPtyPrefix) {
		return false
	}

	if g.sandboxRegistry == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "sandbox registry is unavailable"})
		return true
	}

	switch {
	case path == "/pty" && c.Request.Method == MethodPOST:
		g.handlePtyCreate(c)
	case strings.HasSuffix(path, "/output") && c.Request.Method == MethodGET:
		g.handlePtyOutput(c)
	case strings.HasSuffix(path, "/input") && c.Request.Method == MethodPOST:
		g.handlePtySendInput(c)
	case strings.HasSuffix(path, "/resize") && c.Request.Method == MethodPOST:
		g.handlePtyResize(c)
	case c.Request.Method == http.MethodDelete:
		g.handlePtyKill(c)
	default:
		c.JSON(http.StatusNotFound, gin.H{"error": "unknown pty endpoint"})
	}
	return true
}

func (g *MCPGateway) getSandboxForPty(c *gin.Context) sandbox.Sandbox {
	instanceID := c.GetHeader(constants.HeaderEnvInstanceID)
	if instanceID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "missing " + constants.HeaderEnvInstanceID + " header"})
		return nil
	}

	sb := g.sandboxRegistry.GetSandbox(instanceID)
	if sb == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "sandbox instance not found: " + instanceID})
		return nil
	}
	return sb
}

func parsePtyPid(c *gin.Context) (uint32, bool) {
	path := c.Param("path")
	// path is like /pty/42/output, /pty/42/input, /pty/42/resize, /pty/42
	parts := strings.Split(strings.TrimPrefix(path, "/pty/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "missing pid in path"})
		return 0, false
	}
	pid, err := strconv.ParseUint(parts[0], 10, 32)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid pid: " + parts[0]})
		return 0, false
	}
	return uint32(pid), true
}

// ---------------------------------------------------------------------------
// Create PTY
// ---------------------------------------------------------------------------

type ptyCreateRequest struct {
	Cols uint32 `json:"cols" binding:"required"`
	Rows uint32 `json:"rows" binding:"required"`
	User string `json:"user"`
	Cwd  string `json:"cwd"`
}

func (g *MCPGateway) handlePtyCreate(c *gin.Context) {
	instanceID := c.GetHeader(constants.HeaderEnvInstanceID)
	if instanceID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "missing " + constants.HeaderEnvInstanceID + " header"})
		return
	}

	routeContext := g.sandboxRegistry.GetRouteContext(instanceID)
	if routeContext == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "sandbox route context not found: " + instanceID})
		return
	}

	var req ptyCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body: " + err.Error()})
		return
	}

	if req.Cols == 0 {
		req.Cols = 80
	}
	if req.Rows == 0 {
		req.Rows = 24
	}

	startRoute, err := resolveEnvdRoute(routeContext, "/process.Process/Start")
	if err != nil {
		log.Errorf("[pty-proxy] resolve envd CreatePty route failed: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to resolve envd route: " + err.Error()})
		return
	}

	// Use a detached context so the envd Start stream outlives this HTTP
	// handler. c.Request.Context() is cancelled when the handler returns,
	// which would immediately kill the stream and lose all PTY output.
	pumpCtx, pumpCancel := context.WithCancel(context.Background())
	startStream, pid, err := openEnvdPtyStartStream(
		pumpCtx,
		startRoute,
		req.User,
		req.Cwd,
		req.Cols,
		req.Rows,
	)
	if err != nil {
		pumpCancel()
		log.Errorf("[pty-proxy] CreatePty via envd failed: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create pty: " + err.Error()})
		return
	}

	key := fmt.Sprintf("%s:%d", instanceID, pid)
	broadcaster := newPtyBroadcaster(pumpCancel)
	g.ptyBroadcasters.Store(key, broadcaster)

	go g.ptyOutputPump(pumpCtx, instanceID, pid, startStream, broadcaster, key)

	log.Infof("[pty-proxy] created pty pid=%d for instance=%s", pid, instanceID)
	c.JSON(http.StatusOK, gin.H{"pid": pid})
}

// ---------------------------------------------------------------------------
// PTY Output (SSE stream)
// ---------------------------------------------------------------------------

func (g *MCPGateway) handlePtyOutput(c *gin.Context) {
	instanceID := c.GetHeader(constants.HeaderEnvInstanceID)
	if instanceID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "missing " + constants.HeaderEnvInstanceID + " header"})
		return
	}

	pid, ok := parsePtyPid(c)
	if !ok {
		return
	}

	key := fmt.Sprintf("%s:%d", instanceID, pid)

	// Happy path: broadcaster exists (PTY was created on this api-service node).
	if val, loaded := g.ptyBroadcasters.Load(key); loaded {
		broadcaster := val.(*ptyBroadcaster)
		subID, ch, active := broadcaster.subscribe()
		if active {
			defer broadcaster.unsubscribe(subID)
			g.streamPtyEventsSSE(c, ch)
			return
		}
	}

	// Fallback: PTY was created on another node, or pump already stopped.
	routeContext := g.sandboxRegistry.GetRouteContext(instanceID)
	if routeContext == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "sandbox instance not found: " + instanceID})
		return
	}
	g.handlePtyOutputDirect(c, routeContext, pid)
}

func (g *MCPGateway) streamPtyEventsSSE(c *gin.Context, ch <-chan ptyOutputEvent) {
	c.Header(HeaderContentType, ContentTypeSSE)
	c.Header(HeaderCacheControl, "no-cache")
	c.Header(HeaderConnection, "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	c.Header("Access-Control-Allow-Origin", "*")

	flusher, hasFlusher := c.Writer.(http.Flusher)
	if hasFlusher {
		flusher.Flush()
	}

	ctx := c.Request.Context()
	heartbeat := time.NewTicker(ptySSEHeartbeatInterval)
	defer heartbeat.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-heartbeat.C:
			_, _ = fmt.Fprint(c.Writer, ": keepalive\n\n")
			if hasFlusher {
				flusher.Flush()
			}
		case evt, ok := <-ch:
			if !ok {
				return
			}
			writePtySSEEvent(c.Writer, evt)
			if hasFlusher {
				flusher.Flush()
			}
			if evt.eventType == "end" || evt.eventType == "error" {
				return
			}
		}
	}
}

// handlePtyOutputDirect is the fallback for distributed deployments where the
// PTY was created on a different api-service node. It connects to envd
// directly and keeps the stream alive with a shorter keepalive interval.
func (g *MCPGateway) handlePtyOutputDirect(c *gin.Context, routeContext *service.SandboxRouteContext, pid uint32) {
	c.Header(HeaderContentType, ContentTypeSSE)
	c.Header(HeaderCacheControl, "no-cache")
	c.Header(HeaderConnection, "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	c.Header("Access-Control-Allow-Origin", "*")

	flusher, hasFlusher := c.Writer.(http.Flusher)
	if hasFlusher {
		flusher.Flush()
	}

	connectRoute, err := resolveEnvdRoute(routeContext, "/process.Process/Connect")
	if err != nil {
		_, _ = fmt.Fprintf(c.Writer, "data: {\"error\":\"%s\"}\n\n", "failed to resolve envd route: "+err.Error())
		if hasFlusher {
			flusher.Flush()
		}
		return
	}

	onStdout := func(stdout string) {
		encoded := base64.StdEncoding.EncodeToString([]byte(stdout))
		_, _ = fmt.Fprintf(c.Writer, "data: {\"pty\":\"%s\"}\n\n", encoded)
		if hasFlusher {
			flusher.Flush()
		}
	}
	onStderr := func(stderr string) {
		encoded := base64.StdEncoding.EncodeToString([]byte(stderr))
		_, _ = fmt.Fprintf(c.Writer, "data: {\"stderr\":\"%s\"}\n\n", encoded)
		if hasFlusher {
			flusher.Flush()
		}
	}

	ctx := c.Request.Context()
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		stream, err := openEnvdPtyConnectStream(ctx, connectRoute, pid)
		if err != nil {
			if isSandboxSDKRetryableStreamError(err) {
				if !sleepWithContext(ctx, ptyRetryBaseDelay) {
					return
				}
				continue
			}
			_, _ = fmt.Fprintf(c.Writer, "data: {\"error\":\"%s\"}\n\n", err.Error())
			if hasFlusher {
				flusher.Flush()
			}
			return
		}

		result, err := waitEnvdPtyStream(stream, onStdout, onStderr, func() {
			_, _ = fmt.Fprint(c.Writer, ": keepalive\n\n")
			if hasFlusher {
				flusher.Flush()
			}
		})
		stream.close()
		if err != nil {
			if isSandboxSDKRetryableStreamError(err) {
				if !sleepWithContext(ctx, ptyRetryBaseDelay) {
					return
				}
				continue
			}
			_, _ = fmt.Fprintf(c.Writer, "data: {\"error\":\"%s\"}\n\n", err.Error())
			if hasFlusher {
				flusher.Flush()
			}
			return
		}

		if result != nil {
			_, _ = fmt.Fprintf(c.Writer, "data: {\"end\":{\"exit_code\":%d}}\n\n", result.ExitCode)
		}
		if hasFlusher {
			flusher.Flush()
		}
		return
	}
}

func writePtySSEEvent(w http.ResponseWriter, evt ptyOutputEvent) {
	switch evt.eventType {
	case "pty":
		encoded := base64.StdEncoding.EncodeToString([]byte(evt.data))
		_, _ = fmt.Fprintf(w, "data: {\"pty\":\"%s\"}\n\n", encoded)
	case "stderr":
		encoded := base64.StdEncoding.EncodeToString([]byte(evt.data))
		_, _ = fmt.Fprintf(w, "data: {\"stderr\":\"%s\"}\n\n", encoded)
	case "end":
		_, _ = fmt.Fprintf(w, "data: {\"end\":{\"exit_code\":%d}}\n\n", evt.exitCode)
	case "error":
		_, _ = fmt.Fprintf(w, "data: {\"error\":\"%s\"}\n\n", evt.data)
	}
}

// isSandboxSDKRetryableStreamError detects transient sandbox SDK stream
// failures that should reconnect instead of terminating the PTY session.
//
// The SDK timeout type is internal, so we match on the error string. We also
// treat EOF-style transport drops as retryable because long-lived PTY streams
// can be interrupted by transient proxy/network issues while the process
// itself remains alive.
func isSandboxSDKRetryableStreamError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	trimmed := strings.TrimSpace(msg)
	if trimmed == "eof" || strings.HasSuffix(trimmed, ": eof") {
		return true
	}
	if strings.Contains(msg, "context deadline exceeded") &&
		strings.Contains(msg, "exceeding 'timeout'") {
		return true
	}

	retryableMarkers := []string{
		"http status 502",
		"bad gateway",
		"gateway timeout",
		"service unavailable",
		"code = unavailable",
		"unavailable",
		"unexpected eof",
		"transport is closing",
		"connection reset by peer",
		"client connection lost",
		"stream terminated by rst_stream",
		"deadline_exceeded",
		"canceled",
		"i/o timeout",
		"broken pipe",
		"peer closed connection",
		"server disconnected",
	}
	for _, marker := range retryableMarkers {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

func sleepWithContext(ctx context.Context, delay time.Duration) bool {
	if delay <= 0 {
		return true
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (g *MCPGateway) retryPtyControlOperation(
	ctx context.Context,
	instanceID string,
	pid uint32,
	opName string,
	fn func(sb sandbox.Sandbox) error,
) error {
	var lastErr error

	for attempt := 1; attempt <= ptyRetryAttempts; attempt++ {
		sb := g.sandboxRegistry.GetSandbox(instanceID)
		if sb == nil {
			return fmt.Errorf("sandbox instance not found: %s", instanceID)
		}

		if err := fn(sb); err != nil {
			lastErr = err
			if !isSandboxSDKRetryableStreamError(err) || attempt == ptyRetryAttempts {
				return err
			}

			log.Warnf(
				"[pty-proxy] %s pid=%d attempt=%d/%d hit retryable error, retrying: %v",
				opName,
				pid,
				attempt,
				ptyRetryAttempts,
				err,
			)
			if !sleepWithContext(ctx, time.Duration(attempt)*ptyRetryBaseDelay) {
				return ctx.Err()
			}
			continue
		}

		return nil
	}

	return lastErr
}

// ---------------------------------------------------------------------------
// PTY Input / Resize / Kill
// ---------------------------------------------------------------------------

type ptyInputRequest struct {
	Data string `json:"data" binding:"required"`
}

func (g *MCPGateway) handlePtySendInput(c *gin.Context) {
	instanceID := c.GetHeader(constants.HeaderEnvInstanceID)
	if instanceID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "missing " + constants.HeaderEnvInstanceID + " header"})
		return
	}

	pid, ok := parsePtyPid(c)
	if !ok {
		return
	}

	var req ptyInputRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body: " + err.Error()})
		return
	}

	data, err := base64.StdEncoding.DecodeString(req.Data)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid base64 data: " + err.Error()})
		return
	}

	if err := g.retryPtyControlOperation(
		c.Request.Context(),
		instanceID,
		pid,
		"SendPtyInput",
		func(sb sandbox.Sandbox) error {
			return sb.Commands().SendPtyInput(c.Request.Context(), pid, data)
		},
	); err != nil {
		log.Errorf("[pty-proxy] SendPtyInput pid=%d failed: %v", pid, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to send pty input: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"ok": true})
}

type ptyResizeRequest struct {
	Cols uint32 `json:"cols" binding:"required"`
	Rows uint32 `json:"rows" binding:"required"`
}

func (g *MCPGateway) handlePtyResize(c *gin.Context) {
	instanceID := c.GetHeader(constants.HeaderEnvInstanceID)
	if instanceID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "missing " + constants.HeaderEnvInstanceID + " header"})
		return
	}

	pid, ok := parsePtyPid(c)
	if !ok {
		return
	}

	var req ptyResizeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body: " + err.Error()})
		return
	}

	if err := g.retryPtyControlOperation(
		c.Request.Context(),
		instanceID,
		pid,
		"ResizePty",
		func(sb sandbox.Sandbox) error {
			return sb.Commands().ResizePty(c.Request.Context(), pid, sandbox.PtySize{Rows: req.Rows, Cols: req.Cols})
		},
	); err != nil {
		log.Errorf("[pty-proxy] ResizePty pid=%d failed: %v", pid, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to resize pty: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (g *MCPGateway) handlePtyKill(c *gin.Context) {
	sb := g.getSandboxForPty(c)
	if sb == nil {
		return
	}

	pid, ok := parsePtyPid(c)
	if !ok {
		return
	}

	killed, err := sb.Commands().Kill(c.Request.Context(), pid)
	if err != nil {
		log.Errorf("[pty-proxy] Kill pid=%d failed: %v", pid, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to kill pty: " + err.Error()})
		return
	}

	// Signal the background pump goroutine to stop.
	instanceID := c.GetHeader(constants.HeaderEnvInstanceID)
	key := fmt.Sprintf("%s:%d", instanceID, pid)
	if val, ok := g.ptyBroadcasters.Load(key); ok {
		val.(*ptyBroadcaster).cancel()
	}

	c.JSON(http.StatusOK, gin.H{"killed": killed})
}
