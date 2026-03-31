package service

import (
	"context"
	"encoding/json"
	backend "envhub/models"
	"io"
	"net/http"
	"strings"
	"testing"
)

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
		"http://sandbox.test/mcp",
		"mcp-token",
		map[string]string{
			"X-Sandbox-ID":   "sandbox-1",
			"X-Access-Token": "token-1",
			"X-Sandbox-Port": "8081",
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
		if auth != "Bearer mcp-token" {
			t.Fatalf("expected bearer token on all requests, got %q (seen=%v)", auth, seenAuth)
		}
	}
	for _, sandboxID := range seenSandboxIDs {
		if sandboxID != "sandbox-1" {
			t.Fatalf("expected sandbox id header sandbox-1, got %q (seen=%v)", sandboxID, seenSandboxIDs)
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}
