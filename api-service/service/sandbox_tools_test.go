package service

import (
	"fmt"
	"testing"

	sandbox "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go"
)

func TestSandboxEntryHeadersForPath_UsesServicePortForHTTPRoutes(t *testing.T) {
	entry := &sandboxEntry{
		servicePort:   8081,
		tunnelHeaders: map[string]string{"X-Sandbox-ID": "sb-1", "X-Access-Token": "token"},
	}

	headers := entry.headersForPath("/functions/list")

	if got := headers["X-Sandbox-Port"]; got != "8081" {
		t.Fatalf("expected service port 8081, got %q", got)
	}
	if got := headers["X-Sandbox-ID"]; got != "sb-1" {
		t.Fatalf("expected sandbox id to be preserved, got %q", got)
	}
}

func TestSandboxEntryHeadersForPath_UsesMCPPortForMCPRoutes(t *testing.T) {
	entry := &sandboxEntry{
		servicePort:   8081,
		tunnelHeaders: map[string]string{"X-Sandbox-ID": "sb-1"},
	}

	headers := entry.headersForPath("/mcp")

	want := fmt.Sprintf("%d", sandbox.McpPort)
	if got := headers["X-Sandbox-Port"]; got != want {
		t.Fatalf("expected MCP port %q, got %q", want, got)
	}
}

func TestSandboxEntryHeadersForPath_UsesMCPPortForGatewayAPIRoutes(t *testing.T) {
	entry := &sandboxEntry{
		servicePort:   8081,
		tunnelHeaders: map[string]string{"X-Sandbox-ID": "sb-1"},
	}

	headers := entry.headersForPath("/api/servers")

	want := fmt.Sprintf("%d", sandbox.McpPort)
	if got := headers["X-Sandbox-Port"]; got != want {
		t.Fatalf("expected MCP port %q, got %q", want, got)
	}
}

func TestSandboxEntryHeadersForCustomMCP_UsesServicePort(t *testing.T) {
	entry := &sandboxEntry{
		servicePort:   8081,
		tunnelHeaders: map[string]string{"X-Sandbox-ID": "sb-1", "X-Access-Token": "token"},
	}

	headers := entry.headersForCustomMCP()

	if got := headers["X-Sandbox-Port"]; got != "8081" {
		t.Fatalf("expected custom MCP to use service port 8081, got %q", got)
	}
	if got := headers["X-Sandbox-ID"]; got != "sb-1" {
		t.Fatalf("expected sandbox id to be preserved, got %q", got)
	}
	if got := headers["X-Access-Token"]; got != "token" {
		t.Fatalf("expected access token to be preserved, got %q", got)
	}
}
