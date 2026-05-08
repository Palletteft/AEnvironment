package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"api-service/constants"
	"api-service/service"

	sandbox "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go"
	"github.com/gin-gonic/gin"
)

func testMCPProxyCredential() string {
	return strings.Join([]string{"mcp", "session"}, "-")
}

func testMCPProxyAccessHeaderValue() string {
	return strings.Join([]string{"access", "session", "1"}, "-")
}

func TestMCPGatewayHTTPProxyRewritesHostHeader(t *testing.T) {
	gin.SetMode(gin.TestMode)

	type backendResponse struct {
		Host string `json:"host"`
		Path string `json:"path"`
	}

	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(backendResponse{
			Host: r.Host,
			Path: r.URL.Path,
		})
	}))
	defer backend.Close()

	router := gin.New()
	NewMCPGateway(router.Group("/"), nil)

	proxyServer := httptest.NewServer(router)
	defer proxyServer.Close()

	req, err := http.NewRequest(http.MethodGet, proxyServer.URL+"/functions/list", nil)
	if err != nil {
		t.Fatalf("failed to create proxy request: %v", err)
	}
	req.Host = "compass.llm.test.shopee.io"
	req.Header.Set(constants.HeaderMCPServerURL, backend.URL)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("proxy request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", resp.StatusCode)
	}

	var got backendResponse
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatalf("failed to parse backend response: %v", err)
	}

	backendURL, err := url.Parse(backend.URL)
	if err != nil {
		t.Fatalf("failed to parse backend URL: %v", err)
	}

	if got.Host != backendURL.Host {
		t.Fatalf("expected proxied Host %q, got %q", backendURL.Host, got.Host)
	}
	if got.Path != "/functions/list" {
		t.Fatalf("expected proxied path %q, got %q", "/functions/list", got.Path)
	}
}

func TestSandboxProxyToolsListUsesServicePortForCustomTools(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var seenPorts []string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPorts = append(seenPorts, r.Header.Get("X-Sandbox-Port"))
		body, _ := io.ReadAll(r.Body)

		var req struct {
			Method string `json:"method"`
		}
		_ = json.Unmarshal(body, &req)

		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2024-11-05","capabilities":{"tools":{}},"serverInfo":{"name":"custom","version":"1.0.0"}}}`))
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"open-web:open_web"}]}}`))
		default:
			t.Fatalf("unexpected method received by backend: %s", req.Method)
		}
	}))
	defer backend.Close()

	registry := service.NewSandboxRegistry(nil, sandbox.ConnectionConfig{})
	registry.Register(
		"sb-1",
		nil,
		[]string{service.CapabilityCommands, service.CapabilityFilesystem},
		"base",
		backend.URL,
		8081,
		map[string]string{
			"X-Sandbox-ID":   "sandbox-1",
			"X-Access-Token": testMCPProxyAccessHeaderValue(),
			"X-Sandbox-Port": "50005",
		},
		testMCPProxyCredential(),
	)

	gateway := &MCPGateway{sandboxRegistry: registry}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`))
	req.Header.Set(constants.HeaderEnvInstanceID, "sb-1")
	req.Header.Set("X-Sandbox-Port", "50005")
	c.Request = req

	tools := gateway.proxyToolsList(c, backend.URL, nil, "sb-1")
	if len(tools) != 1 {
		t.Fatalf("expected 1 custom tool, got %d", len(tools))
	}

	if len(seenPorts) == 0 {
		t.Fatalf("expected backend to receive requests")
	}
	for _, port := range seenPorts {
		if port != "8081" {
			t.Fatalf("expected all custom MCP requests to use service port 8081, got %q (seen=%v)", port, seenPorts)
		}
	}
}

func TestSandboxProxyToolsListUsesMCPPortForMCPGateway(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var seenPorts []string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPorts = append(seenPorts, r.Header.Get("X-Sandbox-Port"))
		body, _ := io.ReadAll(r.Body)

		var req struct {
			Method string `json:"method"`
		}
		_ = json.Unmarshal(body, &req)

		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2024-11-05","capabilities":{"tools":{}},"serverInfo":{"name":"custom","version":"1.0.0"}}}`))
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"notion:API-create-a-comment"}]}}`))
		default:
			t.Fatalf("unexpected method received by backend: %s", req.Method)
		}
	}))
	defer backend.Close()

	registry := service.NewSandboxRegistry(nil, sandbox.ConnectionConfig{})
	registry.Register(
		"sb-1",
		nil,
		[]string{service.CapabilityCommands, service.CapabilityFilesystem},
		"mcp-gateway",
		backend.URL,
		8081,
		map[string]string{
			"X-Sandbox-ID":   "sandbox-1",
			"X-Access-Token": testMCPProxyAccessHeaderValue(),
		},
		testMCPProxyCredential(),
	)

	gateway := &MCPGateway{sandboxRegistry: registry}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`))
	req.Header.Set(constants.HeaderEnvInstanceID, "sb-1")
	c.Request = req

	tools := gateway.proxyToolsList(c, backend.URL, nil, "sb-1")
	if len(tools) != 1 {
		t.Fatalf("expected 1 custom tool, got %d", len(tools))
	}

	if len(seenPorts) == 0 {
		t.Fatalf("expected backend to receive requests")
	}
	for _, port := range seenPorts {
		if port != "50005" {
			t.Fatalf("expected all MCP gateway requests to use port 50005, got %q (seen=%v)", port, seenPorts)
		}
	}
}

func TestSandboxHealthCheckUsesReadinessProbe(t *testing.T) {
	gin.SetMode(gin.TestMode)

	registry := service.NewSandboxRegistry(nil, sandbox.ConnectionConfig{})
	registry.Register(
		"sb-1",
		nil,
		[]string{service.CapabilityCommands, service.CapabilityFilesystem},
		"base",
		"https://sandbox.example.com",
		8081,
		nil,
		"",
	)

	called := false
	registry.SetReadinessProbe(func(ctx context.Context, sb sandbox.Sandbox, pollInterval time.Duration) error {
		called = true
		if pollInterval != service.DefaultSandboxReadinessProbeInterval {
			t.Fatalf("expected poll interval %s, got %s", service.DefaultSandboxReadinessProbeInterval, pollInterval)
		}
		return nil
	})

	router := gin.New()
	NewMCPGateway(router.Group("/"), registry)

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	req.Header.Set(constants.HeaderEnvInstanceID, "sb-1")
	resp := httptest.NewRecorder()

	router.ServeHTTP(resp, req)

	if resp.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", resp.Code)
	}
	if !called {
		t.Fatal("expected sandbox readiness probe to be called")
	}

	var body map[string]interface{}
	if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
		t.Fatalf("failed to decode health response: %v", err)
	}

	if body["success"] != true {
		t.Fatalf("expected success=true, got %v", body["success"])
	}

	data, ok := body["data"].(map[string]interface{})
	if !ok {
		t.Fatalf("expected data object, got %T", body["data"])
	}
	if data["status"] != "healthy" {
		t.Fatalf("expected healthy status, got %v", data["status"])
	}
}

func TestSandboxHealthCheckReturnsUnhealthyWhenReadinessFails(t *testing.T) {
	gin.SetMode(gin.TestMode)

	registry := service.NewSandboxRegistry(nil, sandbox.ConnectionConfig{})
	registry.Register(
		"sb-1",
		nil,
		[]string{service.CapabilityCommands, service.CapabilityFilesystem},
		"base",
		"https://sandbox.example.com",
		8081,
		nil,
		"",
	)

	registry.SetReadinessProbe(func(ctx context.Context, sb sandbox.Sandbox, pollInterval time.Duration) error {
		return errors.New("command probe failed: HTTP 500")
	})

	router := gin.New()
	NewMCPGateway(router.Group("/"), registry)

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	req.Header.Set(constants.HeaderEnvInstanceID, "sb-1")
	resp := httptest.NewRecorder()

	router.ServeHTTP(resp, req)

	if resp.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected status 503, got %d", resp.Code)
	}

	var body map[string]interface{}
	if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
		t.Fatalf("failed to decode health response: %v", err)
	}

	if body["success"] != false {
		t.Fatalf("expected success=false, got %v", body["success"])
	}
	if got, _ := body["error"].(string); !strings.Contains(got, "HTTP 500") {
		t.Fatalf("expected readiness error in response, got %q", got)
	}
}

func TestParseToolCallTimeout(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		meta    map[string]interface{}
		want    time.Duration
		found   bool
		wantErr bool
	}{
		{
			name:  "missing meta",
			meta:  nil,
			found: false,
		},
		{
			name:  "missing timeout field",
			meta:  map[string]interface{}{"other": 1},
			found: false,
		},
		{
			name:  "valid timeout",
			meta:  map[string]interface{}{toolCallTimeoutMetaKey: 12.5},
			want:  12500 * time.Millisecond,
			found: true,
		},
		{
			name:    "invalid type",
			meta:    map[string]interface{}{toolCallTimeoutMetaKey: "fast"},
			wantErr: true,
		},
		{
			name:    "non-positive timeout",
			meta:    map[string]interface{}{toolCallTimeoutMetaKey: 0},
			wantErr: true,
		},
		{
			name:  "clamped timeout",
			meta:  map[string]interface{}{toolCallTimeoutMetaKey: 9999},
			want:  maxToolCallTimeout,
			found: true,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, found, err := parseToolCallTimeout(tc.meta)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if found != tc.found {
				t.Fatalf("expected found=%v, got %v", tc.found, found)
			}
			if got != tc.want {
				t.Fatalf("expected timeout %s, got %s", tc.want, got)
			}
		})
	}
}

func TestToolCallHTTPTimeout(t *testing.T) {
	t.Parallel()

	if got := toolCallHTTPTimeout(nil); got != customToolCallDefaultHTTPTimeout {
		t.Fatalf("expected default timeout %s, got %s", customToolCallDefaultHTTPTimeout, got)
	}

	timeout := 1500 * time.Millisecond
	if got := toolCallHTTPTimeout(&timeout); got != timeout+toolCallTimeoutGrace {
		t.Fatalf("expected hinted timeout %s, got %s", timeout+toolCallTimeoutGrace, got)
	}
}

func TestSandboxProxyToolCallPreservesMeta(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var forwardedCall map[string]interface{}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)

		var req struct {
			Method string                 `json:"method"`
			Params map[string]interface{} `json:"params"`
		}
		_ = json.Unmarshal(body, &req)

		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2024-11-05","capabilities":{"tools":{}},"serverInfo":{"name":"custom","version":"1.0.0"}}}`))
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/call":
			forwardedCall = req.Params
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":2,"result":{"content":[{"type":"text","text":"ok"}]}}`))
		default:
			t.Fatalf("unexpected method received by backend: %s", req.Method)
		}
	}))
	defer backend.Close()

	registry := service.NewSandboxRegistry(nil, sandbox.ConnectionConfig{})
	registry.Register(
		"sb-1",
		nil,
		[]string{service.CapabilityCommands, service.CapabilityFilesystem},
		"base",
		backend.URL,
		8081,
		map[string]string{
			"X-Sandbox-ID":   "sandbox-1",
			"X-Access-Token": testMCPProxyAccessHeaderValue(),
			"X-Sandbox-Port": "50005",
		},
		testMCPProxyCredential(),
	)

	gateway := &MCPGateway{sandboxRegistry: registry}

	body := []byte(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"search","arguments":{"query":"hello"},"_meta":{"aenv_timeout_seconds":12.5}}}`)
	params := json.RawMessage(`{"name":"search","arguments":{"query":"hello"},"_meta":{"aenv_timeout_seconds":12.5}}`)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
	req.Header.Set(constants.HeaderEnvInstanceID, "sb-1")
	c.Request = req

	if !gateway.handleSandboxToolCall(c, backend.URL, json.RawMessage("2"), body, params) {
		t.Fatal("expected tools/call to be handled")
	}
	if w.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", w.Code)
	}
	if forwardedCall == nil {
		t.Fatal("expected backend to receive forwarded tools/call request")
	}

	meta, ok := forwardedCall["_meta"].(map[string]interface{})
	if !ok {
		t.Fatalf("expected forwarded _meta, got %#v", forwardedCall["_meta"])
	}
	if meta[toolCallTimeoutMetaKey] != 12.5 {
		t.Fatalf("expected forwarded timeout hint 12.5, got %#v", meta[toolCallTimeoutMetaKey])
	}
}
