package controller

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"api-service/constants"
	log "api-service/logger"

	sandbox "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go"
	"github.com/gin-gonic/gin"
)

// PTY proxy path constants.
const (
	PathPtyPrefix = "/pty"
)

// handlePtyRoutes dispatches PTY requests to the appropriate handler.
// Returns true if the request was handled.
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

type ptyCreateRequest struct {
	Cols uint32 `json:"cols" binding:"required"`
	Rows uint32 `json:"rows" binding:"required"`
	User string `json:"user"`
	Cwd  string `json:"cwd"`
}

func (g *MCPGateway) handlePtyCreate(c *gin.Context) {
	sb := g.getSandboxForPty(c)
	if sb == nil {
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

	handle, err := sb.Commands().CreatePty(
		c.Request.Context(),
		sandbox.PtySize{Rows: req.Rows, Cols: req.Cols},
		sandbox.CommandCreatePtyOpts{User: req.User, Cwd: req.Cwd},
	)
	if err != nil {
		log.Errorf("[pty-proxy] CreatePty failed: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create pty: " + err.Error()})
		return
	}

	pid := handle.PID
	// Drain the stream in background to prevent resource leak.
	// The process lives on the sandbox; the client will use ConnectToProcess
	// via GET /pty/{pid}/output to establish its own output stream.
	go func() {
		_, _ = handle.Wait(nil, nil)
	}()

	log.Infof("[pty-proxy] created pty pid=%d for instance=%s", pid, c.GetHeader(constants.HeaderEnvInstanceID))
	c.JSON(http.StatusOK, gin.H{"pid": pid})
}

func (g *MCPGateway) handlePtyOutput(c *gin.Context) {
	sb := g.getSandboxForPty(c)
	if sb == nil {
		return
	}

	pid, ok := parsePtyPid(c)
	if !ok {
		return
	}

	handle, err := sb.Commands().ConnectToProcess(c.Request.Context(), pid)
	if err != nil {
		log.Errorf("[pty-proxy] ConnectToProcess pid=%d failed: %v", pid, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to connect to pty: " + err.Error()})
		return
	}

	c.Header(HeaderContentType, ContentTypeSSE)
	c.Header(HeaderCacheControl, "no-cache")
	c.Header(HeaderConnection, "keep-alive")
	c.Header("Access-Control-Allow-Origin", "*")

	flusher, hasFlusher := c.Writer.(http.Flusher)

	result, err := handle.Wait(
		func(stdout string) {
			encoded := base64.StdEncoding.EncodeToString([]byte(stdout))
			_, _ = fmt.Fprintf(c.Writer, "data: {\"pty\":\"%s\"}\n\n", encoded)
			if hasFlusher {
				flusher.Flush()
			}
		},
		func(stderr string) {
			encoded := base64.StdEncoding.EncodeToString([]byte(stderr))
			_, _ = fmt.Fprintf(c.Writer, "data: {\"stderr\":\"%s\"}\n\n", encoded)
			if hasFlusher {
				flusher.Flush()
			}
		},
	)

	if err != nil {
		_, _ = fmt.Fprintf(c.Writer, "data: {\"error\":\"%s\"}\n\n", err.Error())
	} else if result != nil {
		_, _ = fmt.Fprintf(c.Writer, "data: {\"end\":{\"exit_code\":%d}}\n\n", result.ExitCode)
	}
	if hasFlusher {
		flusher.Flush()
	}
}

type ptyInputRequest struct {
	Data string `json:"data" binding:"required"`
}

func (g *MCPGateway) handlePtySendInput(c *gin.Context) {
	sb := g.getSandboxForPty(c)
	if sb == nil {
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

	if err := sb.Commands().SendPtyInput(c.Request.Context(), pid, data); err != nil {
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
	sb := g.getSandboxForPty(c)
	if sb == nil {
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

	if err := sb.Commands().ResizePty(c.Request.Context(), pid, sandbox.PtySize{Rows: req.Rows, Cols: req.Cols}); err != nil {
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

	c.JSON(http.StatusOK, gin.H{"killed": killed})
}
