package service

import (
	"context"
	"fmt"
	"time"

	backend "envhub/models"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/mcp"
	log "github.com/sirupsen/logrus"
)

// ToolsDiscoveryService creates a temporary env instance, calls MCP list_tools,
// updates envhub with the discovered tools, then cleans up the instance.
type ToolsDiscoveryService struct {
	instanceService EnvInstanceService
	backendClient   *BackendClient
}

func NewToolsDiscoveryService(instanceService EnvInstanceService, backendClient *BackendClient) *ToolsDiscoveryService {
	return &ToolsDiscoveryService{
		instanceService: instanceService,
		backendClient:   backendClient,
	}
}

// DiscoverAndUpdateTools runs in a goroutine: create instance -> list_tools -> update envhub -> delete instance.
func (s *ToolsDiscoveryService) DiscoverAndUpdateTools(env *backend.Env) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	instance, err := s.instanceService.CreateEnvInstance(env)
	if err != nil {
		log.Warnf("tools discovery: failed to create instance for %s-%s: %v", env.Name, env.Version, err)
		return
	}

	defer func() {
		if delErr := s.instanceService.DeleteEnvInstance(instance.ID); delErr != nil {
			log.Warnf("tools discovery: failed to delete instance %s: %v", instance.ID, delErr)
		}
	}()

	mcpURL := fmt.Sprintf("http://%s:%s/mcp", instance.IP, instance.Port)

	tools, err := listMCPTools(ctx, mcpURL)
	if err != nil {
		log.Warnf("tools discovery: failed to list tools for %s-%s: %v", env.Name, env.Version, err)
		return
	}

	if err := s.backendClient.UpdateEnvTools(env.Name, env.Version, tools); err != nil {
		log.Warnf("tools discovery: failed to update tools for %s-%s: %v", env.Name, env.Version, err)
		return
	}

	log.Infof("tools discovery: updated %d tools for %s-%s", len(tools), env.Name, env.Version)
}

// listMCPTools connects to the MCP server, initializes the session, and returns all tools.
// Retries up to 5 times with increasing delays to wait for the container to be ready.
func listMCPTools(ctx context.Context, mcpURL string) ([]mcp.Tool, error) {
	var lastErr error
	for attempt := 0; attempt < 5; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(attempt*5) * time.Second):
			}
		}

		tools, err := doListTools(ctx, mcpURL)
		if err != nil {
			lastErr = err
			log.Debugf("tools discovery: attempt %d failed: %v", attempt+1, err)
			continue
		}
		return tools, nil
	}
	return nil, fmt.Errorf("all retries failed: %w", lastErr)
}

func doListTools(ctx context.Context, mcpURL string) ([]mcp.Tool, error) {
	mcpClient, err := client.NewStreamableHttpClient(mcpURL)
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
