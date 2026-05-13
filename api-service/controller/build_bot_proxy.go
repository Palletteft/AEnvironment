package controller

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

const headerBuildBotTarget = "AEnv-BuildBot-Target"

// BuildBotProxy forwards remote build requests to a pool of build-bot workers.
type BuildBotProxy struct {
	targetsMu sync.RWMutex
	targets   []string
	targetSet map[string]struct{}
	rngMu     sync.Mutex
	rng       *rand.Rand

	routeMu    sync.RWMutex
	taskRoutes map[string]string
}

func NewBuildBotProxy(targets []string) *BuildBotProxy {
	proxy := &BuildBotProxy{
		rng:        rand.New(rand.NewSource(time.Now().UnixNano())),
		taskRoutes: make(map[string]string),
	}
	proxy.SetTargets(targets)
	return proxy
}

func (p *BuildBotProxy) SetTargets(targets []string) {
	normalized, targetSet := normalizeBuildBotTargets(targets)

	p.targetsMu.Lock()
	p.targets = normalized
	p.targetSet = targetSet
	p.targetsMu.Unlock()

	p.routeMu.Lock()
	for taskID, target := range p.taskRoutes {
		if _, ok := targetSet[target]; !ok {
			delete(p.taskRoutes, taskID)
		}
	}
	p.routeMu.Unlock()
}

func normalizeBuildBotTargets(targets []string) ([]string, map[string]struct{}) {
	normalized := make([]string, 0, len(targets))
	targetSet := make(map[string]struct{}, len(targets))
	for _, target := range targets {
		if target == "" {
			continue
		}
		normalizedTarget, err := normalizeBuildBotTarget(target, 8089)
		if err != nil {
			log.Printf("[build-bot-proxy] skipping invalid target %q: %v", target, err)
			continue
		}
		if _, ok := targetSet[normalizedTarget]; ok {
			continue
		}
		normalized = append(normalized, normalizedTarget)
		targetSet[normalizedTarget] = struct{}{}
	}
	return normalized, targetSet
}

func (p *BuildBotProxy) RegisterRoutes(group *gin.RouterGroup) {
	group.POST("/trigger", p.Trigger)
	group.GET("/tasks", p.ListTasks)
	group.GET("/tasks/:taskID", p.GetTask)
	group.GET("/tasks/:taskID/logs", p.GetTaskLogs)
	group.GET("/tasks/:taskID/stream", p.StreamTask)
}

func normalizeBuildBotTarget(raw string, defaultPort int) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("empty target")
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", fmt.Errorf("unsupported scheme %q", parsed.Scheme)
	}
	host := parsed.Hostname()
	if host == "" {
		return "", fmt.Errorf("missing host")
	}
	port := parsed.Port()
	if port == "" {
		port = strconv.Itoa(defaultPort)
	}
	return (&url.URL{
		Scheme: parsed.Scheme,
		Host:   net.JoinHostPort(host, port),
	}).String(), nil
}

func (p *BuildBotProxy) Trigger(c *gin.Context) {
	target, err := p.nextTarget()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	if err := enableSandboxTemplatePreparation(c.Request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	p.forward(c, target, "/api/trigger")
}

func enableSandboxTemplatePreparation(r *http.Request) error {
	body, hasBody, err := snapshotRequestBody(r)
	if err != nil {
		return fmt.Errorf("failed to read request body: %w", err)
	}
	if !hasBody || len(strings.TrimSpace(string(body))) == 0 {
		return fmt.Errorf("request body is required")
	}

	var payload map[string]interface{}
	if err := json.Unmarshal(body, &payload); err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	if payload == nil {
		payload = map[string]interface{}{}
	}
	payload["prepare_sandbox_template"] = true

	rewritten, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("failed to rewrite trigger request: %w", err)
	}
	restoreRequestBody(r, rewritten, true)
	r.Header.Set("Content-Type", "application/json")
	return nil
}

func (p *BuildBotProxy) ListTasks(c *gin.Context) {
	target, err := p.targetForTaskRequest(c.Request, "")
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	p.forward(c, target, "/api/tasks")
}

func (p *BuildBotProxy) GetTask(c *gin.Context) {
	p.forwardTaskPath(c, "")
}

func (p *BuildBotProxy) GetTaskLogs(c *gin.Context) {
	p.forwardTaskPath(c, "logs")
}

func (p *BuildBotProxy) StreamTask(c *gin.Context) {
	p.forwardTaskPath(c, "stream")
}

func (p *BuildBotProxy) forwardTaskPath(c *gin.Context, suffix string) {
	taskID := c.Param("taskID")
	if taskID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "taskID is required"})
		return
	}
	target, err := p.targetForTaskRequest(c.Request, taskID)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": err.Error()})
		return
	}
	proxyPath := "/api/tasks/" + taskID
	if suffix != "" {
		proxyPath += "/" + suffix
	}
	p.forward(c, target, proxyPath)
}

func (p *BuildBotProxy) targetForTaskRequest(r *http.Request, taskID string) (string, error) {
	if target := p.targetFromHeader(r); target != "" {
		return target, nil
	}
	if taskID != "" {
		if target := p.targetForTask(taskID); target != "" {
			return target, nil
		}
	}
	return p.nextTarget()
}

func (p *BuildBotProxy) targetFromHeader(r *http.Request) string {
	target, err := normalizeBuildBotTarget(r.Header.Get(headerBuildBotTarget), 8089)
	if err != nil {
		return ""
	}
	p.targetsMu.RLock()
	defer p.targetsMu.RUnlock()
	if _, ok := p.targetSet[target]; ok {
		return target
	}
	return ""
}

func (p *BuildBotProxy) nextTarget() (string, error) {
	return p.randomTarget(nil)
}

func (p *BuildBotProxy) randomTarget(excluded map[string]struct{}) (string, error) {
	p.targetsMu.RLock()
	defer p.targetsMu.RUnlock()

	if len(p.targets) == 0 {
		return "", fmt.Errorf("build-bot target pool is empty")
	}
	choices := make([]string, 0, len(p.targets))
	for _, target := range p.targets {
		if _, skip := excluded[target]; skip {
			continue
		}
		choices = append(choices, target)
	}
	if len(choices) == 0 {
		return "", fmt.Errorf("all build-bot targets are unavailable")
	}
	p.rngMu.Lock()
	idx := p.rng.Intn(len(choices))
	p.rngMu.Unlock()
	return choices[idx], nil
}

func (p *BuildBotProxy) targetForTask(taskID string) string {
	p.routeMu.RLock()
	defer p.routeMu.RUnlock()
	return p.taskRoutes[taskID]
}

func (p *BuildBotProxy) recordTaskRoute(taskID, target string) {
	if taskID == "" || target == "" {
		return
	}
	p.routeMu.Lock()
	defer p.routeMu.Unlock()
	p.taskRoutes[taskID] = target
}

func (p *BuildBotProxy) forward(c *gin.Context, target string, proxyPath string) {
	body, hasBody, err := snapshotRequestBody(c.Request)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "failed to read request body: " + err.Error()})
		return
	}

	attempted := map[string]struct{}{}
	for {
		attempted[target] = struct{}{}
		restoreRequestBody(c.Request, body, hasBody)
		err := p.forwardOnce(c, target, proxyPath)
		if err == nil {
			return
		}
		log.Printf("[build-bot-proxy] forward %s %s to %s failed: %v", c.Request.Method, proxyPath, target, err)

		nextTarget, selectErr := p.randomTarget(attempted)
		if selectErr != nil {
			http.Error(c.Writer, "failed to forward request to build-bot", http.StatusBadGateway)
			return
		}
		target = nextTarget
		log.Printf("[build-bot-proxy] retrying %s %s on %s", c.Request.Method, proxyPath, target)
	}
}

func snapshotRequestBody(r *http.Request) ([]byte, bool, error) {
	if r.Body == nil || r.Body == http.NoBody {
		return nil, false, nil
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, false, err
	}
	if err := r.Body.Close(); err != nil {
		return nil, false, err
	}
	return body, true, nil
}

func restoreRequestBody(r *http.Request, body []byte, hasBody bool) {
	if !hasBody {
		r.Body = http.NoBody
		r.ContentLength = 0
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))
}

func (p *BuildBotProxy) forwardOnce(c *gin.Context, target string, proxyPath string) error {
	targetURL, err := url.Parse(target)
	if err != nil {
		return fmt.Errorf("invalid build-bot target: %w", err)
	}

	isTrigger := c.Request.Method == http.MethodPost && proxyPath == "/api/trigger"
	proxy := httputil.NewSingleHostReverseProxy(targetURL)
	originalDirector := proxy.Director
	proxy.Director = func(req *http.Request) {
		originalDirector(req)
		req.URL.Scheme = targetURL.Scheme
		req.URL.Host = targetURL.Host
		req.URL.Path = proxyPath
		req.URL.RawPath = ""
		req.Host = targetURL.Host
		req.Header.Del(headerBuildBotTarget)
	}
	if isTrigger {
		proxy.ModifyResponse = p.modifyTriggerResponse(target)
	}
	var proxyErr error
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		proxyErr = err
	}

	log.Printf("[build-bot-proxy] forwarding %s %s to %s", c.Request.Method, proxyPath, target)
	proxy.ServeHTTP(c.Writer, c.Request)
	return proxyErr
}

func (p *BuildBotProxy) modifyTriggerResponse(target string) func(*http.Response) error {
	return func(resp *http.Response) error {
		resp.Header.Set(headerBuildBotTarget, target)
		if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
			return nil
		}

		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return err
		}
		resp.Body.Close()

		taskID := extractBuildBotTaskID(body)
		p.recordTaskRoute(taskID, target)

		resp.Body = io.NopCloser(bytes.NewReader(body))
		resp.ContentLength = int64(len(body))
		resp.Header.Set("Content-Length", strconv.Itoa(len(body)))
		return nil
	}
}

func extractBuildBotTaskID(body []byte) string {
	var payload struct {
		TaskID string `json:"task_id"`
		Data   struct {
			TaskID string `json:"task_id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return ""
	}
	if payload.TaskID != "" {
		return payload.TaskID
	}
	return payload.Data.TaskID
}
