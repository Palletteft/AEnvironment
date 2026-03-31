package service

import (
	"context"
	"fmt"
	"net/http"
	"time"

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
}

func NewToolsDiscoveryService(serviceRegistry *EnvInstanceServiceRegistry, backendClient *BackendClient) *ToolsDiscoveryService {
	return &ToolsDiscoveryService{
		serviceRegistry: serviceRegistry,
		backendClient:   backendClient,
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
	if healthURL != "" {
		log.Infof("tools discovery [%s]: waiting for health check at %s", envKey, healthURL)
		if err := waitForHealthy(ctx, healthURL, 90*time.Second); err != nil {
			log.Warnf("tools discovery [%s]: health check timed out: %v", envKey, err)
			s.setStatus(env, "Failed")
			return
		}
		log.Infof("tools discovery [%s]: instance is healthy", envKey)
	}

	log.Infof("tools discovery [%s]: calling MCP list_tools at %s", envKey, mcpURL)
	customTools, err := listMCPTools(ctx, mcpURL, instance.McpToken)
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
