package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	apimodels "api-service/models"
	backend "envhub/models"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/client/transport"
	"github.com/mark3labs/mcp-go/mcp"
	log "github.com/sirupsen/logrus"
)

// ToolsDiscoveryService creates a temporary env instance, calls MCP list_tools,
// updates envhub with the discovered tools, then cleans up the instance.
type ToolsDiscoveryService struct {
	serviceRegistry *EnvInstanceServiceRegistry
	backendClient   *BackendClient
	sandboxRegistry *SandboxRegistry
}

func NewToolsDiscoveryService(serviceRegistry *EnvInstanceServiceRegistry, backendClient *BackendClient, sandboxRegistry *SandboxRegistry) *ToolsDiscoveryService {
	return &ToolsDiscoveryService{
		serviceRegistry: serviceRegistry,
		backendClient:   backendClient,
		sandboxRegistry: sandboxRegistry,
	}
}

// DiscoverAndUpdateTools runs in a goroutine: create instance -> health check ->
// list_tools -> update envhub -> delete instance.
// It drives the env status: Creating -> Ready (or Failed).
func (s *ToolsDiscoveryService) DiscoverAndUpdateTools(env *backend.Env) {
	envKey := fmt.Sprintf("%s-%s", env.Name, env.Version)
	log.Infof("tools discovery [%s]: start", envKey)

	s.setStatus(env, "Creating")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	instanceService, err := s.serviceRegistry.Get(env.Backend)
	if err != nil {
		log.Warnf("tools discovery [%s]: unsupported backend %q: %v", envKey, env.Backend, err)
		s.setStatus(env, "Failed")
		return
	}

	log.Infof("tools discovery [%s]: creating temp instance (backend=%s)", envKey, env.Backend)
	instance, err := instanceService.CreateEnvInstance(env)
	if err != nil {
		log.Warnf("tools discovery [%s]: failed to create instance: %v", envKey, err)
		s.setStatus(env, "Failed")
		return
	}
	log.Infof("tools discovery [%s]: instance created, id=%s ip=%s port=%s", envKey, instance.ID, instance.IP, instance.Port)

	defer func() {
		log.Infof("tools discovery [%s]: deleting temp instance %s", envKey, instance.ID)
		if delErr := instanceService.DeleteEnvInstance(instance.ID); delErr != nil {
			log.Warnf("tools discovery [%s]: failed to delete instance %s: %v", envKey, instance.ID, delErr)
		} else {
			log.Infof("tools discovery [%s]: instance %s deleted", envKey, instance.ID)
		}
	}()

	// Determine mcpURL and healthURL based on backend type.
	// - sandbox: McpURL is provided directly by the sandbox service; no health check endpoint.
	// - other backends (k8s, standard, local, faas, …): build URLs from IP:Port.
	mcpURL := ""
	healthURL := ""
	switch env.Backend {
	case "sandbox":
		mcpURL = instance.McpURL
	default:
		base := fmt.Sprintf("http://%s:%s", instance.IP, instance.Port)
		mcpURL = base + "/mcp"
		healthURL = base + "/health"
	}

	// Wait for the container to become healthy before calling MCP
	if env.Backend == "sandbox" {
		template := getSandboxTemplate(env)
		if template == "mcp-gateway" {
			headers := map[string]string{}
			if s.sandboxRegistry != nil {
				headers = s.sandboxRegistry.GetTunnelHeadersForPath(instance.ID, "/api/servers")
			}
			log.Infof("tools discovery [%s]: waiting for sandbox MCP servers via %s", envKey, mcpURL)
			if err := waitForSandboxMCPServersReady(ctx, mcpURL, instance.McpToken, headers, 90*time.Second); err != nil {
				log.Warnf("tools discovery [%s]: sandbox MCP servers did not become ready: %v", envKey, err)
				s.setStatus(env, "Failed")
				return
			}
			log.Infof("tools discovery [%s]: sandbox MCP servers are ready", envKey)
		} else {
			headers := map[string]string{}
			if s.sandboxRegistry != nil {
				headers = s.sandboxRegistry.GetTunnelHeadersForCustomMCP(instance.ID)
			}
			log.Infof("tools discovery [%s]: waiting for sandbox service health via %s", envKey, mcpURL)
			if err := waitForSandboxHealthy(ctx, mcpURL, instance.McpToken, headers, 90*time.Second); err != nil {
				log.Warnf("tools discovery [%s]: sandbox service health check timed out: %v", envKey, err)
				s.setStatus(env, "Failed")
				return
			}
			log.Infof("tools discovery [%s]: sandbox service is healthy", envKey)
		}
	} else if healthURL != "" {
		log.Infof("tools discovery [%s]: waiting for health check at %s", envKey, healthURL)
		if err := waitForHealthy(ctx, healthURL, 90*time.Second); err != nil {
			log.Warnf("tools discovery [%s]: health check timed out: %v", envKey, err)
			s.setStatus(env, "Failed")
			return
		}
		log.Infof("tools discovery [%s]: instance is healthy", envKey)
	}

	log.Infof("tools discovery [%s]: calling MCP list_tools at %s", envKey, mcpURL)
	customTools, err := s.listTools(ctx, env.Backend, instance, mcpURL, getSandboxTemplate(env))
	if err != nil {
		log.Warnf("tools discovery [%s]: failed to list tools: %v", envKey, err)
		customTools = nil
	}
	log.Infof("tools discovery [%s]: got %d custom tools", envKey, len(customTools))

	// Merge sandbox builtin tools based on capabilities
	allTools := customTools
	capabilities := GetCapabilitiesFromDeployConfig(env.DeployConfig)
	if capabilities == nil {
		// 与 SandboxEnvInstanceService.resolveTemplate 对齐：未配置 sandbox_template 时默认 base
		template := getSandboxTemplate(env)
		if template == "" {
			template = "base"
		}
		capabilities = GetCapabilitiesForTemplate(template)
	}
	if len(capabilities) > 0 {
		builtinTools := GenerateBuiltinTools(capabilities)
		log.Infof("tools discovery [%s]: adding %d sandbox builtin tools for capabilities %v",
			envKey, len(builtinTools), capabilities)
		allTools = append(allTools, builtinTools...)
	}

	log.Infof("tools discovery [%s]: updating envhub with %d total tools", envKey, len(allTools))
	if err := s.backendClient.UpdateEnvTools(env.Name, env.Version, allTools); err != nil {
		log.Warnf("tools discovery [%s]: failed to update envhub: %v", envKey, err)
		s.setStatus(env, "Failed")
		return
	}

	s.setStatus(env, "Ready")

	toolNames := make([]string, len(allTools))
	for i, t := range allTools {
		toolNames[i] = t.Name
	}
	log.Infof("tools discovery [%s]: done, tools=%v", envKey, toolNames)
}

func (s *ToolsDiscoveryService) setStatus(env *backend.Env, status string) {
	if err := s.backendClient.UpdateEnvStatus(env.Name, env.Version, status); err != nil {
		log.Warnf("tools discovery [%s-%s]: failed to update status to %s: %v",
			env.Name, env.Version, status, err)
	}
}

func waitForSandboxHealthy(ctx context.Context, mcpURL, mcpToken string, tunnelHeaders map[string]string, timeout time.Duration) error {
	return waitForSandboxHealthyWithClient(ctx, mcpURL, mcpToken, tunnelHeaders, timeout, &http.Client{Timeout: 3 * time.Second})
}

func waitForSandboxMCPServersReady(ctx context.Context, mcpURL, mcpToken string, tunnelHeaders map[string]string, timeout time.Duration) error {
	return waitForSandboxMCPServersReadyWithClient(ctx, mcpURL, mcpToken, tunnelHeaders, timeout, &http.Client{Timeout: 3 * time.Second})
}

func waitForSandboxHealthyWithClient(ctx context.Context, mcpURL, mcpToken string, tunnelHeaders map[string]string, timeout time.Duration, httpClient *http.Client) error {
	healthURL, err := sandboxHealthURLFromMCPURL(mcpURL)
	if err != nil {
		return err
	}

	deadline := time.Now().Add(timeout)
	for attempt := 0; ; attempt++ {
		if time.Now().After(deadline) {
			return fmt.Errorf("sandbox health check timed out after %s", timeout)
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
		if reqErr != nil {
			return fmt.Errorf("create sandbox health request: %w", reqErr)
		}
		if mcpToken != "" {
			req.Header.Set("Authorization", "Bearer "+mcpToken)
		}
		for k, v := range tunnelHeaders {
			req.Header.Set(k, v)
		}

		resp, doErr := httpClient.Do(req)
		if doErr == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				log.Debugf("[sandbox-health] attempt=%d url=%s -> 200 OK", attempt+1, healthURL)
				return nil
			}
			log.Debugf("[sandbox-health] attempt=%d url=%s -> status=%d, retrying...", attempt+1, healthURL, resp.StatusCode)
		} else {
			log.Debugf("[sandbox-health] attempt=%d url=%s -> err=%v, retrying...", attempt+1, healthURL, doErr)
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

func waitForSandboxMCPServersReadyWithClient(ctx context.Context, mcpURL, mcpToken string, tunnelHeaders map[string]string, timeout time.Duration, httpClient *http.Client) error {
	serversURL, err := sandboxServersURLFromMCPURL(mcpURL)
	if err != nil {
		return err
	}

	deadline := time.Now().Add(timeout)
	for attempt := 0; ; attempt++ {
		if time.Now().After(deadline) {
			return fmt.Errorf("sandbox MCP servers check timed out after %s", timeout)
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, serversURL, nil)
		if reqErr != nil {
			return fmt.Errorf("create sandbox servers request: %w", reqErr)
		}
		if mcpToken != "" {
			req.Header.Set("Authorization", "Bearer "+mcpToken)
		}
		for k, v := range tunnelHeaders {
			req.Header.Set(k, v)
		}

		resp, doErr := httpClient.Do(req)
		if doErr == nil {
			body, readErr := io.ReadAll(resp.Body)
			resp.Body.Close()
			if readErr != nil {
				log.Debugf("[sandbox-servers] attempt=%d url=%s -> read err=%v, retrying...", attempt+1, serversURL, readErr)
			} else if resp.StatusCode == http.StatusOK {
				servers, parseErr := parseSandboxServersResponse(body)
				if parseErr != nil {
					log.Debugf("[sandbox-servers] attempt=%d url=%s -> parse err=%v, retrying...", attempt+1, serversURL, parseErr)
				} else {
					ready, failed, done := sandboxServersReady(servers)
					if done && ready > 0 {
						log.Debugf("[sandbox-servers] attempt=%d url=%s -> ready=%d failed=%d", attempt+1, serversURL, ready, failed)
						return nil
					}
					if done && failed > 0 && ready == 0 {
						return fmt.Errorf("all sandbox MCP servers failed to initialize")
					}
					log.Debugf("[sandbox-servers] attempt=%d url=%s -> ready=%d failed=%d total=%d, retrying...", attempt+1, serversURL, ready, failed, len(servers))
				}
			} else {
				log.Debugf("[sandbox-servers] attempt=%d url=%s -> status=%d, retrying...", attempt+1, serversURL, resp.StatusCode)
			}
		} else {
			log.Debugf("[sandbox-servers] attempt=%d url=%s -> err=%v, retrying...", attempt+1, serversURL, doErr)
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

func sandboxHealthURLFromMCPURL(mcpURL string) (string, error) {
	parsed, err := url.Parse(mcpURL)
	if err != nil {
		return "", fmt.Errorf("parse sandbox mcp url: %w", err)
	}
	parsed.Path = "/health"
	parsed.RawPath = ""
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String(), nil
}

func sandboxServersURLFromMCPURL(mcpURL string) (string, error) {
	parsed, err := url.Parse(mcpURL)
	if err != nil {
		return "", fmt.Errorf("parse sandbox mcp url: %w", err)
	}
	parsed.Path = "/api/servers"
	parsed.RawPath = ""
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String(), nil
}

func parseSandboxServersResponse(body []byte) ([]map[string]interface{}, error) {
	var list []map[string]interface{}
	if err := json.Unmarshal(body, &list); err == nil {
		return list, nil
	}

	var wrapped struct {
		Servers []map[string]interface{} `json:"servers"`
	}
	if err := json.Unmarshal(body, &wrapped); err != nil {
		return nil, fmt.Errorf("parse sandbox servers response: %w", err)
	}
	return wrapped.Servers, nil
}

func sandboxServersReady(servers []map[string]interface{}) (ready, failed int, done bool) {
	if len(servers) == 0 {
		return 0, 0, false
	}

	done = true
	for _, server := range servers {
		status, _ := server["init_status"].(string)
		switch status {
		case "Ready":
			ready++
		case "Failed":
			failed++
		default:
			done = false
		}
	}
	return ready, failed, done
}

func (s *ToolsDiscoveryService) listTools(ctx context.Context, backend string, instance *apimodels.EnvInstance, mcpURL string, sandboxTemplate string) ([]mcp.Tool, error) {
	if backend == "sandbox" {
		return s.listSandboxMCPTools(ctx, instance, sandboxTemplate)
	}
	mcpToken := ""
	if instance != nil {
		mcpToken = instance.McpToken
	}
	return listMCPTools(ctx, mcpURL, mcpToken)
}

func getSandboxTemplate(env *backend.Env) string {
	if dc := env.DeployConfig; dc != nil {
		if t, ok := dc["sandbox_template"].(string); ok {
			return t
		}
	}
	return ""
}

// waitForHealthy polls the health endpoint until it returns 200 or the timeout expires.
func waitForHealthy(ctx context.Context, healthURL string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	httpClient := &http.Client{Timeout: 3 * time.Second}

	for attempt := 0; ; attempt++ {
		if time.Now().After(deadline) {
			return fmt.Errorf("health check timed out after %s", timeout)
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		resp, err := httpClient.Get(healthURL)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				log.Debugf("[health-check] attempt=%d url=%s -> 200 OK", attempt+1, healthURL)
				return nil
			}
			log.Debugf("[health-check] attempt=%d url=%s -> status=%d, retrying...", attempt+1, healthURL, resp.StatusCode)
		} else {
			log.Debugf("[health-check] attempt=%d url=%s -> err=%v, retrying...", attempt+1, healthURL, err)
		}

		wait := 3 * time.Second
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}

// listMCPTools connects to the MCP server, initializes the session, and returns all tools.
// Retries up to 3 times (health check should have already ensured readiness).
func listMCPTools(ctx context.Context, mcpURL, mcpToken string) ([]mcp.Tool, error) {
	const maxRetries = 3
	var lastErr error
	for attempt := 0; attempt < maxRetries; attempt++ {
		if attempt > 0 {
			wait := time.Duration(attempt*3) * time.Second
			log.Debugf("[list-tools] retry attempt %d/%d, waiting %s before next try", attempt+1, maxRetries, wait)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(wait):
			}
		}

		log.Debugf("[list-tools] attempt %d/%d: connecting to %s", attempt+1, maxRetries, mcpURL)
		tools, err := doListTools(ctx, mcpURL, mcpToken)
		if err != nil {
			lastErr = err
			log.Debugf("[list-tools] attempt %d/%d failed: %v", attempt+1, maxRetries, err)
			continue
		}
		log.Debugf("[list-tools] attempt %d/%d succeeded: got %d tools", attempt+1, maxRetries, len(tools))
		return tools, nil
	}
	return nil, fmt.Errorf("all %d retries failed: %w", maxRetries, lastErr)
}

func doListTools(ctx context.Context, mcpURL, mcpToken string) ([]mcp.Tool, error) {
	opts := []transport.StreamableHTTPCOption{}
	if mcpToken != "" {
		opts = append(opts, transport.WithHTTPHeaders(map[string]string{
			"Authorization": "Bearer " + mcpToken,
		}))
	}

	mcpClient, err := client.NewStreamableHttpClient(mcpURL, opts...)
	if err != nil {
		return nil, fmt.Errorf("create client: %w", err)
	}

	if _, err := mcpClient.Initialize(ctx, mcp.InitializeRequest{}); err != nil {
		return nil, fmt.Errorf("initialize: %w", err)
	}

	result, err := mcpClient.ListTools(ctx, mcp.ListToolsRequest{})
	if err != nil {
		return nil, fmt.Errorf("list tools: %w", err)
	}

	return result.Tools, nil
}

func (s *ToolsDiscoveryService) listSandboxMCPTools(ctx context.Context, instance *apimodels.EnvInstance, sandboxTemplate string) ([]mcp.Tool, error) {
	if instance == nil {
		return nil, fmt.Errorf("sandbox instance is nil")
	}
	if instance.McpURL == "" {
		return nil, fmt.Errorf("sandbox instance mcp url is empty")
	}

	headers := map[string]string{}
	if s.sandboxRegistry != nil {
		if sandboxTemplate == "mcp-gateway" {
			headers = s.sandboxRegistry.GetTunnelHeadersForPath(instance.ID, "/mcp")
		} else {
			headers = s.sandboxRegistry.GetTunnelHeadersForCustomMCP(instance.ID)
		}
	}

	const maxRetries = 3
	var lastErr error
	for attempt := 0; attempt < maxRetries; attempt++ {
		if attempt > 0 {
			wait := time.Duration(attempt*3) * time.Second
			log.Debugf("sandbox tools discovery: retry attempt %d, waiting %s before next try", attempt+1, wait)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(wait):
			}
		}

		tools, err := doListSandboxTools(ctx, instance.McpURL, instance.McpToken, headers)
		if err != nil {
			lastErr = err
			log.Debugf("sandbox tools discovery: attempt %d/%d failed for %s: %v", attempt+1, maxRetries, instance.ID, err)
			continue
		}
		return tools, nil
	}
	return nil, fmt.Errorf("all %d sandbox retries failed: %w", maxRetries, lastErr)
}

func doListSandboxTools(ctx context.Context, mcpURL, mcpToken string, tunnelHeaders map[string]string) ([]mcp.Tool, error) {
	return doListSandboxToolsWithClient(ctx, mcpURL, mcpToken, tunnelHeaders, &http.Client{Timeout: 15 * time.Second})
}

func doListSandboxToolsWithClient(ctx context.Context, mcpURL, mcpToken string, tunnelHeaders map[string]string, httpClient *http.Client) ([]mcp.Tool, error) {
	session := &toolsDiscoveryMCPSession{
		url:           mcpURL,
		mcpToken:      mcpToken,
		tunnelHeaders: cloneHeaders(tunnelHeaders),
		client:        httpClient,
	}

	if _, err := session.send(ctx, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"aenv-tools-discovery","version":"1.0.0"}}}`); err != nil {
		return nil, fmt.Errorf("initialize: %w", err)
	}
	if _, err := session.send(ctx, `{"jsonrpc":"2.0","method":"notifications/initialized"}`); err != nil {
		log.Debugf("sandbox tools discovery: notifications/initialized failed: %v", err)
	}

	data, err := session.send(ctx, `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`)
	if err != nil {
		return nil, fmt.Errorf("tools/list: %w", err)
	}

	var rpcResp struct {
		Result struct {
			Tools []mcp.Tool `json:"tools"`
		} `json:"result"`
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(data, &rpcResp); err != nil {
		return nil, fmt.Errorf("parse tools/list response: %w", err)
	}
	if rpcResp.Error != nil {
		return nil, fmt.Errorf("rpc error [%d]: %s", rpcResp.Error.Code, rpcResp.Error.Message)
	}

	return rpcResp.Result.Tools, nil
}

type toolsDiscoveryMCPSession struct {
	url           string
	mcpToken      string
	sessionID     string
	tunnelHeaders map[string]string
	client        *http.Client
}

func (s *toolsDiscoveryMCPSession) send(ctx context.Context, body string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url, bytes.NewReader([]byte(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if s.mcpToken != "" {
		req.Header.Set("Authorization", "Bearer "+s.mcpToken)
	}
	if s.sessionID != "" {
		req.Header.Set("Mcp-Session-Id", s.sessionID)
	}
	for k, v := range s.tunnelHeaders {
		req.Header.Set(k, v)
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
		s.sessionID = sid
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusAccepted {
		return nil, fmt.Errorf("http %d: %s", resp.StatusCode, truncateBody(data))
	}

	return extractMCPResponseData(data, resp.Header.Get("Content-Type")), nil
}

func extractMCPResponseData(data []byte, contentType string) []byte {
	if contentType != "text/event-stream" && contentType != "text/event-stream; charset=utf-8" {
		return data
	}
	for _, line := range bytes.Split(data, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if bytes.HasPrefix(line, []byte("data:")) {
			return bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
		}
	}
	return data
}
