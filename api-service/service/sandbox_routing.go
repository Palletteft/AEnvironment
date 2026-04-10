package service

import (
	"fmt"
	"net/url"
	"strings"

	sandbox "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go"
)

type SandboxRouteIntent string

const (
	SandboxRouteIntentServiceHealth    SandboxRouteIntent = "service_health"
	SandboxRouteIntentGatewayServers   SandboxRouteIntent = "gateway_servers"
	SandboxRouteIntentMCP              SandboxRouteIntent = "mcp_endpoint"
	SandboxRouteIntentCustomServiceMCP SandboxRouteIntent = "custom_service_mcp"
	SandboxRouteIntentServicePath      SandboxRouteIntent = "service_path"
)

type SandboxRouteContext struct {
	SandboxID     string
	Template      string
	McpURL        string
	SecureBaseURL string
	McpToken      string
	ServicePort   int
	TunnelHeaders map[string]string
}

type SandboxResolvedRoute struct {
	URL     string
	Headers map[string]string
}

func (c *SandboxRouteContext) ResolveRoute(intent SandboxRouteIntent) (*SandboxResolvedRoute, error) {
	switch intent {
	case SandboxRouteIntentServiceHealth:
		return c.resolve("/health", c.servicePort())
	case SandboxRouteIntentGatewayServers:
		return c.resolve("/api/servers", sandbox.McpPort)
	case SandboxRouteIntentMCP:
		return c.resolve("/mcp", sandbox.McpPort)
	case SandboxRouteIntentCustomServiceMCP:
		return c.resolve("/mcp", c.servicePort())
	default:
		return nil, fmt.Errorf("unsupported sandbox route intent: %s", intent)
	}
}

func (c *SandboxRouteContext) ResolvePath(path string) (*SandboxResolvedRoute, error) {
	port := c.servicePort()
	if isSandboxMCPPath(path) {
		port = sandbox.McpPort
	}
	return c.resolve(path, port)
}

func (c *SandboxRouteContext) ResolveEnvdPath(path string) (*SandboxResolvedRoute, error) {
	if c.SecureBaseURL == "" {
		return nil, fmt.Errorf("sandbox secure route base url is unavailable")
	}

	targetURL, err := sandboxURLWithPath(c.SecureBaseURL, path)
	if err != nil {
		return nil, err
	}

	headers := cloneHeaders(c.TunnelHeaders)
	headers["X-Sandbox-Port"] = fmt.Sprintf("%d", sandbox.DefaultEnvdPort)

	return &SandboxResolvedRoute{
		URL:     targetURL,
		Headers: headers,
	}, nil
}

func (c *SandboxRouteContext) servicePort() int {
	return normalizeSandboxServicePort(c.ServicePort)
}

func (c *SandboxRouteContext) resolve(path string, port int) (*SandboxResolvedRoute, error) {
	targetURL, err := sandboxURLWithPath(c.McpURL, path)
	if err != nil {
		return nil, err
	}

	headers := cloneHeaders(c.TunnelHeaders)
	headers["X-Sandbox-Port"] = fmt.Sprintf("%d", port)
	if c.McpToken != "" {
		headers["Authorization"] = "Bearer " + c.McpToken
	}

	return &SandboxResolvedRoute{
		URL:     targetURL,
		Headers: headers,
	}, nil
}

func sandboxURLWithPath(rawURL, path string) (string, error) {
	parsed, err := url.Parse(normalizeSandboxRouteBaseURL(rawURL))
	if err != nil {
		return "", fmt.Errorf("parse sandbox mcp url: %w", err)
	}
	parsed.Path = path
	parsed.RawPath = ""
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String(), nil
}

func normalizeSandboxRouteBaseURL(rawURL string) string {
	if rawURL == "" {
		return rawURL
	}
	if strings.HasPrefix(rawURL, "https://") || strings.HasPrefix(rawURL, "http://") {
		return rawURL
	}
	return "https://" + rawURL
}
