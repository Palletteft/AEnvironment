package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"api-service/service"

	sandbox "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go"
)

const (
	realEnvAPIBase = "https://compass.llm.test.shopee.io/aenv-api-service"
	realEnvName    = "sweb-0b01001001-1776-spectree-64-sandbox"
)

func loadLocalSandboxConfigRealEnv(t *testing.T) (apiKey, apiURL string) {
	t.Helper()

	data, err := os.ReadFile("../config.json")
	if err != nil {
		t.Skipf("config.json not found, skipping real env PTY e2e test: %v", err)
	}

	var cfg struct {
		Sandbox struct {
			APIKey string `json:"api_key"`
			APIURL string `json:"api_url"`
		} `json:"sandbox"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Skipf("failed to parse config.json, skipping real env PTY e2e test: %v", err)
	}
	if cfg.Sandbox.APIKey == "" {
		t.Skip("sandbox api_key not configured, skipping real env PTY e2e test")
	}
	return cfg.Sandbox.APIKey, cfg.Sandbox.APIURL
}

func normalizeRealEnvSecureBaseURL(raw string) string {
	if strings.HasPrefix(raw, "https://") || strings.HasPrefix(raw, "http://") {
		return raw
	}
	return "https://" + raw
}

func extractSandboxConnectResponseHeadersForTest(header http.Header) map[string]string {
	headers := map[string]string{}
	for key, values := range header {
		if len(values) == 0 {
			continue
		}

		lowerKey := strings.ToLower(strings.TrimSpace(key))
		switch {
		case strings.HasPrefix(lowerKey, "x-"),
			strings.HasPrefix(lowerKey, "e2b-"),
			lowerKey == "authorization",
			lowerKey == "cookie":
			headers[key] = values[0]
		}
	}
	return headers
}

func fetchSandboxConnectRoutingForTest(t *testing.T, instanceID string, timeout int, config sandbox.ConnectionConfig) (string, map[string]string) {
	t.Helper()

	payload, err := json.Marshal(map[string]int{"timeout": timeout})
	if err != nil {
		t.Fatalf("marshal connect request failed: %v", err)
	}

	connectURL := strings.TrimRight(config.APIURL, "/") + "/sandboxes/" + instanceID + "/connect"
	req, err := http.NewRequest(http.MethodPost, connectURL, bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("build connect request failed: %v", err)
	}
	if config.APIKey != "" {
		req.Header.Set("X-API-KEY", config.APIKey)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("sandbox connect request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var body map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&body)
		t.Fatalf("sandbox connect request failed: status=%d body=%v", resp.StatusCode, body)
	}

	var result struct {
		Domain string `json:"domain"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("decode connect response failed: %v", err)
	}
	if result.Domain == "" {
		t.Fatal("connect response missing domain")
	}

	return normalizeRealEnvSecureBaseURL(result.Domain), extractSandboxConnectResponseHeadersForTest(resp.Header)
}

func resolveRouteContextForSandbox(t *testing.T, instanceID string, tunnelHeaders map[string]string, timeout int, config sandbox.ConnectionConfig) *service.SandboxRouteContext {
	t.Helper()

	secureBaseURL, extraHeaders := fetchSandboxConnectRoutingForTest(t, instanceID, timeout, config)
	headers := make(map[string]string, len(tunnelHeaders)+len(extraHeaders))
	for k, v := range tunnelHeaders {
		headers[k] = v
	}
	for k, v := range extraHeaders {
		headers[k] = v
	}

	if host := strings.TrimPrefix(strings.TrimPrefix(secureBaseURL, "https://"), "http://"); host == "localhost" {
		t.Logf("sandbox %s connect domain is localhost; falling back to %s with extra headers=%v", instanceID, config.TunnelSecureDomain, extraHeaders)
		secureBaseURL = normalizeRealEnvSecureBaseURL(config.TunnelSecureDomain)
	}
	t.Logf("using sandbox secure base url for %s: %s (extra headers=%v)", instanceID, secureBaseURL, extraHeaders)

	return &service.SandboxRouteContext{
		SandboxID:     instanceID,
		SecureBaseURL: secureBaseURL,
		TunnelHeaders: headers,
	}
}

func createRealEnvInstance(t *testing.T) string {
	t.Helper()

	body := map[string]any{
		"envName": realEnvName,
		"ttl":     "10m",
		"owner":   "pty-real-env-test",
	}
	payload, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal create request failed: %v", err)
	}

	resp, err := http.Post(realEnvAPIBase+"/env-instance", "application/json", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("create real env instance failed: %v", err)
	}
	defer resp.Body.Close()

	var result struct {
		Success bool `json:"success"`
		Data    struct {
			ID string `json:"id"`
		} `json:"data"`
		Message string `json:"message"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatalf("decode create response failed: %v", err)
	}
	if !result.Success || result.Data.ID == "" {
		t.Fatalf("create real env instance failed: status=%d message=%q", resp.StatusCode, result.Message)
	}
	return result.Data.ID
}

func waitRealEnvRunning(t *testing.T, instanceID string) {
	t.Helper()

	client := &http.Client{Timeout: 15 * time.Second}
	deadline := time.Now().Add(3 * time.Minute)
	for time.Now().Before(deadline) {
		resp, err := client.Get(realEnvAPIBase + "/env-instance/" + instanceID)
		if err != nil {
			t.Fatalf("get real env instance failed: %v", err)
		}

		var result struct {
			Success bool `json:"success"`
			Data    struct {
				Status string `json:"status"`
			} `json:"data"`
			Message string `json:"message"`
		}
		err = json.NewDecoder(resp.Body).Decode(&result)
		resp.Body.Close()
		if err != nil {
			t.Fatalf("decode get response failed: %v", err)
		}
		if result.Success && result.Data.Status == "Running" {
			return
		}
		time.Sleep(3 * time.Second)
	}
	t.Fatalf("real env instance %s did not reach Running within timeout", instanceID)
}

func deleteRealEnvInstance(t *testing.T, instanceID string) {
	t.Helper()

	req, err := http.NewRequest(http.MethodDelete, realEnvAPIBase+"/env-instance/"+instanceID, nil)
	if err != nil {
		t.Logf("warning: build delete request failed: %v", err)
		return
	}
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		t.Logf("warning: delete real env instance failed: %v", err)
		return
	}
	resp.Body.Close()
}

func TestSecureEnvdPtyIdleReconnectOnRealEnv(t *testing.T) {
	apiKey, apiURL := loadLocalSandboxConfigRealEnv(t)

	instanceID := createRealEnvInstance(t)
	t.Logf("created real env instance: %s", instanceID)
	defer deleteRealEnvInstance(t, instanceID)

	waitRealEnvRunning(t, instanceID)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	config := sandbox.ConnectionConfig{APIKey: apiKey}
	if apiURL != "" {
		config.APIURL = apiURL
	}
	config = sandbox.FillDefaultConnectionConfig(config)

	sb, err := sandbox.Connect(ctx, instanceID, 600, config)
	if err != nil {
		t.Fatalf("sandbox.Connect(%s) failed: %v", instanceID, err)
	}

	routeContext := resolveRouteContextForSandbox(t, instanceID, sb.GetSandboxHeaders(), 600, config)

	startRoute, err := resolveEnvdRoute(routeContext, "/process.Process/Start")
	if err != nil {
		t.Fatalf("resolve start route failed: %v", err)
	}

	startCtx, startCancel := context.WithCancel(context.Background())
	startStream, pid, err := openEnvdPtyStartStream(startCtx, startRoute, "user", "/tmp", 120, 40)
	if err != nil {
		startCancel()
		t.Fatalf("open envd start stream on real env failed: %v", err)
	}

	startDone := make(chan error, 1)
	go func() {
		_, waitErr := waitEnvdPtyStream(startStream, nil, nil, nil)
		startDone <- waitErr
	}()

	t.Logf("created real env PTY pid=%d; waiting 40s before reconnect", pid)
	time.Sleep(40 * time.Second)

	startCancel()
	select {
	case waitErr := <-startDone:
		t.Logf("initial real env PTY stream closed after cancellation: %v", waitErr)
	case <-time.After(5 * time.Second):
		t.Log("initial real env PTY stream did not close within 5s after cancellation")
	}

	connectRoute, err := resolveEnvdRoute(routeContext, "/process.Process/Connect")
	if err != nil {
		t.Fatalf("resolve connect route failed: %v", err)
	}

	connectCtx, connectCancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer connectCancel()
	connectStream, err := openEnvdPtyConnectStream(connectCtx, connectRoute, pid)
	if err != nil {
		t.Fatalf("connect to PTY on real env after 40s idle failed: %v", err)
	}
	connectStream.close()

	t.Logf("reconnect to real env PTY pid=%d after 40s idle succeeded", pid)
}
