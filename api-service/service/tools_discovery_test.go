package service

import (
	"context"
	"encoding/json"
	backend "envhub/models"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func testMCPCredential() string {
	return strings.Join([]string{"mcp", "session"}, "-")
}

func testMCPAuthHeader() string {
	return strings.Join([]string{"Bearer", testMCPCredential()}, " ")
}

func testAccessHeaderValue() string {
	return strings.Join([]string{"access", "session", "1"}, "-")
}

func TestBuiltinCapabilitiesWhenDeployHasNoSandboxCapabilities(t *testing.T) {
	env := &backend.Env{
		DeployConfig: map[string]interface{}{
			"backend": "sandbox",
		},
	}
	capabilities := GetCapabilitiesFromDeployConfig(env.DeployConfig)
	if capabilities != nil {
		t.Fatalf("GetCapabilitiesFromDeployConfig: want nil when key absent, got %#v", capabilities)
	}
	template := getSandboxTemplate(env)
	if template != "" {
		t.Fatalf("getSandboxTemplate: want empty, got %q", template)
	}
	if template == "" {
		template = "base"
	}
	capabilities = GetCapabilitiesForTemplate(template)
	if len(capabilities) == 0 {
		t.Fatal("base template should yield non-empty capabilities")
	}
	tools := GenerateBuiltinTools(capabilities)
	if len(tools) == 0 {
		t.Fatal("base capabilities should generate builtin sandbox tools")
	}
}

func TestListSandboxMCPToolsUsesTunnelHeadersAndToken(t *testing.T) {
	var seenPorts []string
	var seenAuth []string
	var seenSandboxIDs []string

	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			seenPorts = append(seenPorts, r.Header.Get("X-Sandbox-Port"))
			seenAuth = append(seenAuth, r.Header.Get("Authorization"))
			seenSandboxIDs = append(seenSandboxIDs, r.Header.Get("X-Sandbox-ID"))

			body, _ := io.ReadAll(r.Body)
			var req struct {
				Method string `json:"method"`
			}
			_ = json.Unmarshal(body, &req)

			resp := &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader("")),
			}
			resp.Header.Set("Content-Type", "application/json")
			resp.Header.Set("Mcp-Session-Id", "session-1")

			switch req.Method {
			case "initialize":
				resp.Body = io.NopCloser(strings.NewReader(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2024-11-05","capabilities":{"tools":{}},"serverInfo":{"name":"custom","version":"1.0.0"}}}`))
			case "notifications/initialized":
				resp.StatusCode = http.StatusAccepted
			case "tools/list":
				resp.Body = io.NopCloser(strings.NewReader(`{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"open-web:open_web","description":"open web","inputSchema":{"type":"object"}}]}}`))
			default:
				t.Fatalf("unexpected method received by backend: %s", req.Method)
			}
			return resp, nil
		}),
	}

	tools, err := doListSandboxToolsWithClient(
		context.Background(),
		&SandboxResolvedRoute{
			URL: "http://sandbox.test/mcp",
			Headers: map[string]string{
				"Authorization":  testMCPAuthHeader(),
				"X-Sandbox-ID":   "sandbox-1",
				"X-Access-Token": testAccessHeaderValue(),
				"X-Sandbox-Port": "8081",
			},
		},
		httpClient,
	)
	if err != nil {
		t.Fatalf("doListSandboxToolsWithClient returned error: %v", err)
	}
	if len(tools) != 1 {
		t.Fatalf("expected 1 tool, got %d", len(tools))
	}
	if tools[0].Name != "open-web:open_web" {
		t.Fatalf("expected tool name open-web:open_web, got %q", tools[0].Name)
	}

	if len(seenPorts) == 0 {
		t.Fatalf("expected backend to receive requests")
	}
	for _, port := range seenPorts {
		if port != "8081" {
			t.Fatalf("expected all requests to use service port 8081, got %q (seen=%v)", port, seenPorts)
		}
	}
	for _, auth := range seenAuth {
		if auth != testMCPAuthHeader() {
			t.Fatalf("expected bearer token on all requests, got %q (seen=%v)", auth, seenAuth)
		}
	}
	for _, sandboxID := range seenSandboxIDs {
		if sandboxID != "sandbox-1" {
			t.Fatalf("expected sandbox id header sandbox-1, got %q (seen=%v)", sandboxID, seenSandboxIDs)
		}
	}
}

func TestSandboxRouteContextResolveRoute(t *testing.T) {
	routeContext := &SandboxRouteContext{
		SandboxID:     "sandbox-1",
		Template:      "mcp-gateway",
		McpURL:        "https://sandbox.example.com/mcp",
		SecureBaseURL: "https://sandbox-router.tunnel.sgw.test.shopee.io",
		McpToken:      testMCPCredential(),
		ServicePort:   8081,
		TunnelHeaders: map[string]string{
			"X-Sandbox-ID":   "sandbox-1",
			"X-Access-Token": testAccessHeaderValue(),
		},
	}

	serversRoute, err := routeContext.ResolveRoute(SandboxRouteIntentGatewayServers)
	if err != nil {
		t.Fatalf("ResolveRoute(gateway_servers) returned error: %v", err)
	}
	if serversRoute.URL != "https://sandbox.example.com/api/servers" {
		t.Fatalf("expected gateway servers URL, got %q", serversRoute.URL)
	}
	if got := serversRoute.Headers["X-Sandbox-Port"]; got != "50005" {
		t.Fatalf("expected MCP port 50005 for gateway servers, got %q", got)
	}
	if got := serversRoute.Headers["Authorization"]; got != testMCPAuthHeader() {
		t.Fatalf("expected bearer token, got %q", got)
	}

	customRoute, err := routeContext.ResolveRoute(SandboxRouteIntentCustomServiceMCP)
	if err != nil {
		t.Fatalf("ResolveRoute(custom_service_mcp) returned error: %v", err)
	}
	if customRoute.URL != "https://sandbox.example.com/mcp" {
		t.Fatalf("expected custom MCP URL, got %q", customRoute.URL)
	}
	if got := customRoute.Headers["X-Sandbox-Port"]; got != "8081" {
		t.Fatalf("expected service port 8081 for custom MCP, got %q", got)
	}

	envdRoute, err := routeContext.ResolveEnvdPath("/process.Process/Connect")
	if err != nil {
		t.Fatalf("ResolveEnvdPath() returned error: %v", err)
	}
	if envdRoute.URL != "https://sandbox-router.tunnel.sgw.test.shopee.io/process.Process/Connect" {
		t.Fatalf("expected envd URL on secure tunnel, got %q", envdRoute.URL)
	}
	if got := envdRoute.Headers["X-Sandbox-Port"]; got != "49983" {
		t.Fatalf("expected envd port 49983, got %q", got)
	}
	if got := envdRoute.Headers["Authorization"]; got != "" {
		t.Fatalf("expected no MCP bearer token on envd route, got %q", got)
	}
}

func TestSandboxHealthURLFromMCPURL(t *testing.T) {
	got, err := sandboxHealthURLFromMCPURL("https://sandbox.example.com/mcp")
	if err != nil {
		t.Fatalf("sandboxHealthURLFromMCPURL returned error: %v", err)
	}
	if got != "https://sandbox.example.com/health" {
		t.Fatalf("expected https://sandbox.example.com/health, got %q", got)
	}
}

func TestSandboxServersURLFromMCPURL(t *testing.T) {
	got, err := sandboxServersURLFromMCPURL("https://sandbox.example.com/mcp")
	if err != nil {
		t.Fatalf("sandboxServersURLFromMCPURL returned error: %v", err)
	}
	if got != "https://sandbox.example.com/api/servers" {
		t.Fatalf("expected https://sandbox.example.com/api/servers, got %q", got)
	}
}

func TestWaitForSandboxHealthyUsesTunnelHeaders(t *testing.T) {
	var seenPorts []string
	var seenSandboxIDs []string
	var seenPaths []string
	var seenAuth []string
	attempts := 0

	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			attempts++
			seenPorts = append(seenPorts, r.Header.Get("X-Sandbox-Port"))
			seenSandboxIDs = append(seenSandboxIDs, r.Header.Get("X-Sandbox-ID"))
			seenPaths = append(seenPaths, r.URL.Path)
			seenAuth = append(seenAuth, r.Header.Get("Authorization"))

			statusCode := http.StatusServiceUnavailable
			if attempts >= 2 {
				statusCode = http.StatusOK
			}

			return &http.Response{
				StatusCode: statusCode,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader("")),
			}, nil
		}),
	}

	err := waitForSandboxHealthyWithClient(
		&SandboxResolvedRoute{
			URL: "https://sandbox.example.com/health",
			Headers: map[string]string{
				"Authorization":  testMCPAuthHeader(),
				"X-Sandbox-ID":   "sandbox-1",
				"X-Access-Token": testAccessHeaderValue(),
				"X-Sandbox-Port": "8081",
			},
		},
		4*time.Second,
		context.Background(),
		httpClient,
	)
	if err != nil {
		t.Fatalf("waitForSandboxHealthyWithClient returned error: %v", err)
	}

	if attempts < 2 {
		t.Fatalf("expected at least 2 attempts, got %d", attempts)
	}
	for _, path := range seenPaths {
		if path != "/health" {
			t.Fatalf("expected all health checks to hit /health, got %q (seen=%v)", path, seenPaths)
		}
	}
	for _, port := range seenPorts {
		if port != "8081" {
			t.Fatalf("expected all health checks to use service port 8081, got %q (seen=%v)", port, seenPorts)
		}
	}
	for _, sandboxID := range seenSandboxIDs {
		if sandboxID != "sandbox-1" {
			t.Fatalf("expected sandbox id header sandbox-1, got %q (seen=%v)", sandboxID, seenSandboxIDs)
		}
	}
	for _, auth := range seenAuth {
		if auth != testMCPAuthHeader() {
			t.Fatalf("expected bearer token on all health checks, got %q (seen=%v)", auth, seenAuth)
		}
	}
}

func TestWaitForSandboxMCPServersReadyUsesGatewayHeaders(t *testing.T) {
	var seenPorts []string
	var seenSandboxIDs []string
	var seenPaths []string
	var seenAuth []string
	attempts := 0

	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			attempts++
			seenPorts = append(seenPorts, r.Header.Get("X-Sandbox-Port"))
			seenSandboxIDs = append(seenSandboxIDs, r.Header.Get("X-Sandbox-ID"))
			seenPaths = append(seenPaths, r.URL.Path)
			seenAuth = append(seenAuth, r.Header.Get("Authorization"))

			body := `[{"name":"notion","init_status":"Initializing"}]`
			if attempts >= 2 {
				body = `[{"name":"notion","init_status":"Ready"}]`
			}

			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(body)),
			}, nil
		}),
	}

	err := waitForSandboxMCPServersReadyWithClient(
		&SandboxResolvedRoute{
			URL: "https://sandbox.example.com/api/servers",
			Headers: map[string]string{
				"Authorization":  testMCPAuthHeader(),
				"X-Sandbox-ID":   "sandbox-1",
				"X-Access-Token": testAccessHeaderValue(),
				"X-Sandbox-Port": "50005",
			},
		},
		4*time.Second,
		context.Background(),
		httpClient,
	)
	if err != nil {
		t.Fatalf("waitForSandboxMCPServersReadyWithClient returned error: %v", err)
	}

	if attempts < 2 {
		t.Fatalf("expected at least 2 attempts, got %d", attempts)
	}
	for _, path := range seenPaths {
		if path != "/api/servers" {
			t.Fatalf("expected all MCP server checks to hit /api/servers, got %q (seen=%v)", path, seenPaths)
		}
	}
	for _, port := range seenPorts {
		if port != "50005" {
			t.Fatalf("expected all MCP server checks to use gateway port 50005, got %q (seen=%v)", port, seenPorts)
		}
	}
	for _, sandboxID := range seenSandboxIDs {
		if sandboxID != "sandbox-1" {
			t.Fatalf("expected sandbox id header sandbox-1, got %q (seen=%v)", sandboxID, seenSandboxIDs)
		}
	}
	for _, auth := range seenAuth {
		if auth != testMCPAuthHeader() {
			t.Fatalf("expected bearer token on all server checks, got %q (seen=%v)", auth, seenAuth)
		}
	}
}

func TestWaitForSandboxMCPServersReadyFailsWhenAllServersFail(t *testing.T) {
	httpClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(`{"servers":[{"name":"notion","init_status":"Failed"}]}`)),
			}, nil
		}),
	}

	err := waitForSandboxMCPServersReadyWithClient(
		&SandboxResolvedRoute{
			URL: "https://sandbox.example.com/api/servers",
			Headers: map[string]string{
				"Authorization":  testMCPAuthHeader(),
				"X-Sandbox-ID":   "sandbox-1",
				"X-Access-Token": testAccessHeaderValue(),
				"X-Sandbox-Port": "50005",
			},
		},
		4*time.Second,
		context.Background(),
		httpClient,
	)
	if err == nil {
		t.Fatal("expected waitForSandboxMCPServersReadyWithClient to fail when all servers fail")
	}
	if !strings.Contains(err.Error(), "all sandbox MCP servers failed") {
		t.Fatalf("expected all-servers-failed error, got %v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}
