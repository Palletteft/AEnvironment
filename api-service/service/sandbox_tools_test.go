package service

import (
	"context"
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

func TestGenerateBuiltinTools_IncludesBinaryWriteTool(t *testing.T) {
	tools := GenerateBuiltinTools([]string{CapabilityFilesystem})

	foundWriteBytes := false
	foundReadBytes := false
	foundWriteFiles := false
	for _, tool := range tools {
		switch tool.Name {
		case "sandbox_write_file_bytes":
			foundWriteBytes = true
		case "sandbox_read_file_bytes":
			foundReadBytes = true
		case "sandbox_write_files":
			foundWriteFiles = true
		}
	}
	if !foundWriteBytes {
		t.Fatalf("expected sandbox_write_file_bytes to be generated for filesystem capability")
	}
	if !foundReadBytes {
		t.Fatalf("expected sandbox_read_file_bytes to be generated for filesystem capability")
	}
	if !foundWriteFiles {
		t.Fatalf("expected sandbox_write_files to be generated for filesystem capability")
	}
}

func TestSandboxToolDispatcher_WriteFileBytesRejectsInvalidBase64(t *testing.T) {
	dispatcher := &SandboxToolDispatcher{}

	result, err := dispatcher.writeFileBytes(context.Background(), map[string]interface{}{
		"path":           "/tmp/blob.bin",
		"content_base64": "%%%not-base64%%%",
	})
	if err != nil {
		t.Fatalf("expected no transport error, got %v", err)
	}
	if result == nil || !result.IsError {
		t.Fatalf("expected tool error result for invalid base64, got %#v", result)
	}
}

func TestSandboxToolDispatcher_WriteFilesRejectsInvalidEntries(t *testing.T) {
	dispatcher := &SandboxToolDispatcher{}

	result, err := dispatcher.writeFiles(context.Background(), map[string]interface{}{
		"entries": []interface{}{
			map[string]interface{}{
				"path":    "/tmp/a.txt",
				"content": "hello",
			},
			map[string]interface{}{
				"path":           "/tmp/b.bin",
				"content_base64": "%%%not-base64%%%",
			},
		},
	})
	if err != nil {
		t.Fatalf("expected no transport error, got %v", err)
	}
	if result == nil || !result.IsError {
		t.Fatalf("expected tool error result for invalid batch entries, got %#v", result)
	}
}

func TestSandboxToolDispatcher_WriteFilesRejectsMissingContent(t *testing.T) {
	dispatcher := &SandboxToolDispatcher{}

	result, err := dispatcher.writeFiles(context.Background(), map[string]interface{}{
		"entries": []interface{}{
			map[string]interface{}{
				"path": "/tmp/a.txt",
			},
		},
	})
	if err != nil {
		t.Fatalf("expected no transport error, got %v", err)
	}
	if result == nil || !result.IsError {
		t.Fatalf("expected tool error result for missing batch content, got %#v", result)
	}
}
