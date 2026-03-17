package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	backend "envhub/models"

	sandbox "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go"
)

// loadSandboxConfig reads api_key and api_url from config.json.
// Returns ("", "") if file not found or parse error, causing tests to skip.
func loadSandboxConfig(t *testing.T) (apiKey, apiURL string) {
	t.Helper()
	data, err := os.ReadFile("../config.json")
	if err != nil {
		t.Skipf("config.json not found, skipping e2e test: %v", err)
	}
	var cfg struct {
		Sandbox struct {
			APIKey string `json:"api_key"`
			APIURL string `json:"api_url"`
		} `json:"sandbox"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Skipf("failed to parse config.json: %v", err)
	}
	if cfg.Sandbox.APIKey == "" {
		t.Skip("sandbox api_key not configured, skipping e2e test")
	}
	return cfg.Sandbox.APIKey, cfg.Sandbox.APIURL
}

// TestSandboxSDK_CreateAndKill creates a sandbox via SDK, verifies it, then kills it.
func TestSandboxSDK_CreateAndKill(t *testing.T) {
	apiKey, apiURL := loadSandboxConfig(t)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	config := sandbox.ConnectionConfig{
		APIKey: apiKey,
	}
	if apiURL != "" {
		config.APIURL = apiURL
	}

	t.Log("creating sandbox with template=base, timeout=60s ...")
	sb, err := sandbox.NewSandbox(ctx, sandbox.CreateOptions{
		Template:         "base",
		Timeout:          60,
		Metadata:         map[string]string{"test": "true"},
		ConnectionConfig: config,
	})
	if err != nil {
		t.Fatalf("failed to create sandbox: %v", err)
	}
	sandboxID := sb.GetSandboxID()
	t.Logf("sandbox created: id=%s", sandboxID)

	defer func() {
		t.Logf("killing sandbox %s ...", sandboxID)
		if _, err := sb.Kill(); err != nil {
			t.Logf("warning: failed to kill sandbox: %v", err)
		}
		t.Log("sandbox killed")
	}()

	// Verify running
	running, err := sb.IsRunning(ctx)
	if err != nil {
		t.Logf("warning: IsRunning returned error (may be expected in test env): %v", err)
	} else {
		t.Logf("sandbox running: %v", running)
	}

	// Get info
	info, err := sb.GetInfo()
	if err != nil {
		t.Logf("warning: GetInfo error: %v", err)
	} else {
		t.Logf("sandbox info: id=%s template=%s state=%s", info.SandboxID, info.TemplateID, info.State)
		if info.SandboxID != sandboxID {
			t.Errorf("expected sandbox ID %s, got %s", sandboxID, info.SandboxID)
		}
	}

	// Get MCP URL
	mcpURL := sb.GetMcpURL()
	t.Logf("mcp URL: %s", mcpURL)
	if mcpURL == "" {
		t.Error("expected non-empty MCP URL")
	}
}

// TestSandboxSDK_ExecuteCommand creates a sandbox and runs a command inside it.
func TestSandboxSDK_ExecuteCommand(t *testing.T) {
	apiKey, apiURL := loadSandboxConfig(t)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	config := sandbox.ConnectionConfig{
		APIKey: apiKey,
	}
	if apiURL != "" {
		config.APIURL = apiURL
	}

	t.Log("creating sandbox ...")
	sb, err := sandbox.NewSandbox(ctx, sandbox.CreateOptions{
		Template:         "base",
		Timeout:          60,
		ConnectionConfig: config,
	})
	if err != nil {
		t.Fatalf("failed to create sandbox: %v", err)
	}
	sandboxID := sb.GetSandboxID()
	t.Logf("sandbox created: id=%s", sandboxID)

	defer func() {
		t.Logf("killing sandbox %s ...", sandboxID)
		sb.Kill()
	}()

	// Execute echo command
	t.Log("executing: echo hello")
	result, err := sb.Commands().Run(ctx, "echo hello", sandbox.CommandRunOpts{})
	if err != nil {
		t.Fatalf("command execution failed: %v", err)
	}
	t.Logf("exit_code=%d stdout=%q stderr=%q", result.ExitCode, result.Stdout, result.Stderr)
	if result.ExitCode != 0 {
		t.Errorf("expected exit code 0, got %d", result.ExitCode)
	}
	if result.Stdout != "hello\n" && result.Stdout != "hello" {
		t.Errorf("expected stdout 'hello', got %q", result.Stdout)
	}

	// Write and read file
	t.Log("writing /tmp/test.txt ...")
	_, err = sb.Files().Write(ctx, "/tmp/test.txt", []byte("sandbox test content"), "user")
	if err != nil {
		t.Fatalf("file write failed: %v", err)
	}

	t.Log("reading /tmp/test.txt ...")
	content, err := sb.Files().Read(ctx, "/tmp/test.txt", "user")
	if err != nil {
		t.Fatalf("file read failed: %v", err)
	}
	t.Logf("file content: %q", string(content))
	if string(content) != "sandbox test content" {
		t.Errorf("expected 'sandbox test content', got %q", string(content))
	}
}

// TestSandboxService_CreateAndDelete tests our SandboxEnvInstanceService end-to-end
// using base template without custom image (kruise path is flaky in test env).
func TestSandboxService_CreateAndDelete(t *testing.T) {
	apiKey, apiURL := loadSandboxConfig(t)

	store := NewMemorySandboxStore()
	svc := NewSandboxEnvInstanceService(apiKey, apiURL, store)

	env := &backend.Env{
		Name:    "e2e-test",
		Version: "0.0.1",
		DeployConfig: map[string]interface{}{
			"sandbox_template": "base",
			"ttl":              "2m",
			"owner":            "unit-test",
		},
	}

	t.Log("creating env instance via SandboxEnvInstanceService ...")
	instance, err := svc.CreateEnvInstance(env)
	if err != nil {
		t.Fatalf("CreateEnvInstance failed: %v", err)
	}
	t.Logf("instance created: id=%s status=%s mcpURL=%s owner=%s ttl=%s",
		instance.ID, instance.Status, instance.McpURL, instance.Owner, instance.TTL)

	if instance.ID == "" {
		t.Error("expected non-empty instance ID")
	}
	if instance.McpURL == "" {
		t.Error("expected non-empty MCP URL")
	}
	if instance.Owner != "unit-test" {
		t.Errorf("expected owner 'unit-test', got %q", instance.Owner)
	}
	if instance.TTL != "2m" {
		t.Errorf("expected TTL '2m', got %q", instance.TTL)
	}

	// Get instance
	t.Logf("getting instance %s ...", instance.ID)
	got, err := svc.GetEnvInstance(instance.ID)
	if err != nil {
		t.Fatalf("GetEnvInstance failed: %v", err)
	}
	t.Logf("got instance: id=%s status=%s", got.ID, got.Status)

	// List instances
	t.Log("listing instances ...")
	list, err := svc.ListEnvInstances("e2e-test")
	if err != nil {
		t.Fatalf("ListEnvInstances failed: %v", err)
	}
	t.Logf("found %d instances for env 'e2e-test'", len(list))
	found := false
	for _, inst := range list {
		if inst.ID == instance.ID {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("created instance %s not found in list", instance.ID)
	}

	// Delete instance
	t.Logf("deleting instance %s ...", instance.ID)
	err = svc.DeleteEnvInstance(instance.ID)
	if err != nil {
		t.Fatalf("DeleteEnvInstance failed: %v", err)
	}
	t.Log("instance deleted successfully")
}

// TestSandboxService_CreateWithCustomImage tests sandbox creation with a custom image (kruise path).
// This may fail if sandbox-manager.test.shopee.io kruise API is unavailable.
func TestSandboxService_CreateWithCustomImage(t *testing.T) {
	apiKey, apiURL := loadSandboxConfig(t)

	store := NewMemorySandboxStore()
	svc := NewSandboxEnvInstanceService(apiKey, apiURL, store)

	env := &backend.Env{
		Name:    "e2e-custom-image",
		Version: "0.0.1",
		Artifacts: []backend.Artifact{
			{Type: "image", Content: "harbor.shopeemobile.com/ai-infra/sandbox-demo:1.1.0"},
		},
		DeployConfig: map[string]interface{}{
			"sandbox_template": "base",
			"ttl":              "2m",
			"owner":            "unit-test",
		},
	}

	t.Log("creating env instance with custom image ...")
	instance, err := svc.CreateEnvInstance(env)
	if err != nil {
		t.Fatalf("CreateEnvInstance failed (kruise path may be down): %v", err)
	}
	t.Logf("instance created: id=%s mcpURL=%s", instance.ID, instance.McpURL)

	defer func() {
		t.Logf("cleaning up instance %s ...", instance.ID)
		svc.DeleteEnvInstance(instance.ID)
	}()

	if instance.ID == "" {
		t.Error("expected non-empty instance ID")
	}
}

// TestSandboxMCPGateway_ToolsList directly tests the sandbox MCP gateway's tools/list endpoint.
// This bypasses the api-service proxy to verify the sandbox MCP gateway itself works.
func TestSandboxMCPGateway_ToolsList(t *testing.T) {
	apiKey, apiURL := loadSandboxConfig(t)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	config := sandbox.ConnectionConfig{APIKey: apiKey}
	if apiURL != "" {
		config.APIURL = apiURL
	}

	// Use mcp-gateway template with a custom image
	image := os.Getenv("TEST_SANDBOX_IMAGE")
	template := os.Getenv("TEST_SANDBOX_TEMPLATE")
	if template == "" {
		template = "mcp-gateway"
	}

	meta := map[string]string{"test": "mcp-gateway-tools"}
	if image != "" {
		meta["e2b.agents.kruise.io/image"] = image
		t.Logf("using custom image: %s", image)
	}

	t.Logf("creating sandbox with template=%s ...", template)
	sb, err := sandbox.NewSandbox(ctx, sandbox.CreateOptions{
		Template:         template,
		Timeout:          120,
		Metadata:         meta,
		ConnectionConfig: config,
	})
	if err != nil {
		t.Fatalf("failed to create sandbox: %v", err)
	}
	sandboxID := sb.GetSandboxID()
	t.Logf("sandbox created: id=%s", sandboxID)

	defer func() {
		t.Logf("killing sandbox %s ...", sandboxID)
		sb.Kill()
	}()

	mcpURL := sb.GetMcpURL()
	t.Logf("MCP URL (raw): %s", mcpURL)
	// Fix double-protocol bug in SDK when mcpGatewayClient is nil
	if idx := strings.Index(mcpURL, "://"); idx >= 0 {
		rest := mcpURL[idx+3:]
		if strings.HasPrefix(rest, "https://") || strings.HasPrefix(rest, "http://") {
			mcpURL = rest
		}
	}
	t.Logf("MCP URL (fixed): %s", mcpURL)

	mcpToken, err := sb.GetMcpToken(ctx)
	t.Logf("MCP token from file: %q (err=%v)", mcpToken, err)

	// If no token, initialize one manually (same as initMcpGatewayToken in service)
	if mcpToken == "" {
		genToken := fmt.Sprintf("test-token-%d", time.Now().UnixNano())
		cmd := fmt.Sprintf("mcp-gateway gateway set-token %s", genToken)
		t.Logf("setting MCP gateway token: %s", cmd)
		res, cmdErr := sb.Commands().Run(ctx, cmd, sandbox.CommandRunOpts{User: "user"})
		if cmdErr != nil {
			t.Logf("warning: set-token command failed: %v", cmdErr)
		} else {
			t.Logf("set-token result: exit=%d stdout=%q stderr=%q", res.ExitCode, res.Stdout, res.Stderr)
			if res.ExitCode == 0 {
				mcpToken = genToken
			}
		}
	}
	t.Logf("MCP token (final): %q", mcpToken)

	headers := sb.GetSandboxHeaders()
	t.Logf("sandbox headers: %v", headers)

	session := &mcpSession{
		url:         mcpURL,
		sandboxID:   sandboxID,
		port:        sandbox.McpPort,
		accessToken: headers["X-Access-Token"],
		mcpToken:    mcpToken,
	}

	// Step 1: Send initialize
	t.Log("--- Step 1: initialize ---")
	initBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"e2e-test","version":"1.0.0"}}}`
	initResp := session.sendRequest(t, initBody)
	t.Logf("initialize response: %s", initResp)
	t.Logf("session ID: %s", session.sessionID)

	// Step 2: Send notifications/initialized
	t.Log("--- Step 2: notifications/initialized ---")
	notifBody := `{"jsonrpc":"2.0","method":"notifications/initialized"}`
	session.sendRequest(t, notifBody)

	// Step 3: Send tools/list
	t.Log("--- Step 3: tools/list ---")
	toolsBody := `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`
	toolsResp := session.sendRequest(t, toolsBody)
	t.Logf("tools/list response: %s", toolsResp)

	// Parse tools
	var rpcResp struct {
		Result struct {
			Tools []json.RawMessage `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(toolsResp), &rpcResp); err != nil {
		t.Fatalf("failed to parse tools/list response: %v", err)
	}
	t.Logf("found %d tool(s)", len(rpcResp.Result.Tools))
	for i, raw := range rpcResp.Result.Tools {
		var tool struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		}
		json.Unmarshal(raw, &tool)
		t.Logf("  [%d] %s - %s", i+1, tool.Name, tool.Description)
	}
}

type mcpSession struct {
	url         string
	sandboxID   string
	port        int
	accessToken string
	mcpToken    string
	sessionID   string
}

func (s *mcpSession) sendRequest(t *testing.T, body string) string {
	t.Helper()

	req, err := http.NewRequest("POST", s.url, bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatalf("failed to create request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("X-Sandbox-ID", s.sandboxID)
	req.Header.Set("X-Sandbox-Port", fmt.Sprintf("%d", s.port))
	if s.accessToken != "" {
		req.Header.Set("X-Access-Token", s.accessToken)
	}
	if s.mcpToken != "" {
		req.Header.Set("Authorization", "Bearer "+s.mcpToken)
	}
	if s.sessionID != "" {
		req.Header.Set("Mcp-Session-Id", s.sessionID)
	}

	t.Logf("POST %s (sandbox=%s, port=%d, hasToken=%v, sessionID=%s)", s.url, s.sandboxID, s.port, s.mcpToken != "", s.sessionID)

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	// Capture session ID
	if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
		s.sessionID = sid
	}

	respBody, _ := io.ReadAll(resp.Body)
	contentType := resp.Header.Get("Content-Type")
	t.Logf("response: HTTP %d, Content-Type=%s, Session-Id=%s, body=%s", resp.StatusCode, contentType, resp.Header.Get("Mcp-Session-Id"), truncateStr(string(respBody), 2000))

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusAccepted {
		t.Fatalf("unexpected status %d", resp.StatusCode)
	}

	// Handle SSE: extract data line
	if strings.Contains(contentType, "text/event-stream") {
		for _, line := range strings.Split(string(respBody), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "data:") {
				return strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			}
		}
		t.Log("warning: SSE response but no data line found")
		return string(respBody)
	}

	return string(respBody)
}

func truncateStr(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}
