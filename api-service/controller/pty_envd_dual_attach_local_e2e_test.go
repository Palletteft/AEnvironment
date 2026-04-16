package controller

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"api-service/service"

	sandbox "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go"
)

func loadLocalSandboxConfigDualAttach(t *testing.T) (apiKey, apiURL string) {
	t.Helper()

	data, err := os.ReadFile("../config.json")
	if err != nil {
		t.Skipf("config.json not found, skipping local envd dual attach e2e test: %v", err)
	}

	var cfg struct {
		Sandbox struct {
			APIKey string `json:"api_key"`
			APIURL string `json:"api_url"`
		} `json:"sandbox"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Skipf("failed to parse config.json, skipping local envd dual attach e2e test: %v", err)
	}
	if cfg.Sandbox.APIKey == "" {
		t.Skip("sandbox api_key not configured, skipping local envd dual attach e2e test")
	}
	return cfg.Sandbox.APIKey, cfg.Sandbox.APIURL
}

func normalizeDualAttachSecureBaseURL(raw string) string {
	if strings.HasPrefix(raw, "https://") || strings.HasPrefix(raw, "http://") {
		return raw
	}
	return "https://" + raw
}

func TestSecureEnvdPtyDualAttachIdleReconnectLocal(t *testing.T) {
	apiKey, apiURL := loadLocalSandboxConfigDualAttach(t)

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()

	config := sandbox.ConnectionConfig{APIKey: apiKey}
	if apiURL != "" {
		config.APIURL = apiURL
	}
	config = sandbox.FillDefaultConnectionConfig(config)

	sb, err := sandbox.NewSandbox(ctx, sandbox.CreateOptions{
		Template:         "base",
		Timeout:          240,
		Metadata:         map[string]string{"test": "pty-envd-dual-attach"},
		ConnectionConfig: config,
	})
	if err != nil {
		t.Fatalf("failed to create sandbox: %v", err)
	}
	defer func() {
		if _, killErr := sb.Kill(); killErr != nil {
			t.Logf("warning: failed to kill sandbox: %v", killErr)
		}
	}()

	if err := service.WaitForSandboxReady(ctx, sb); err != nil {
		t.Fatalf("sandbox did not become ready: %v", err)
	}

	routeContext := resolveRouteContextForSandbox(t, sb.GetSandboxID(), sb.GetSandboxHeaders(), 240, config)

	startRoute, err := resolveEnvdRoute(routeContext, "/process.Process/Start")
	if err != nil {
		t.Fatalf("resolve start route failed: %v", err)
	}

	startCtx, startCancel := context.WithCancel(context.Background())
	defer startCancel()
	startStream, pid, err := openEnvdPtyStartStream(startCtx, startRoute, "user", "/tmp", 120, 40)
	if err != nil {
		t.Fatalf("open envd start stream failed: %v", err)
	}
	defer startStream.close()

	startDone := make(chan error, 1)
	go func() {
		_, waitErr := waitEnvdPtyStream(startStream, nil, nil, nil)
		startDone <- waitErr
	}()

	connectRoute, err := resolveEnvdRoute(routeContext, "/process.Process/Connect")
	if err != nil {
		t.Fatalf("resolve connect route failed: %v", err)
	}

	secondCtx, secondCancel := context.WithCancel(context.Background())
	defer secondCancel()
	secondStream, err := openEnvdPtyConnectStream(secondCtx, connectRoute, pid)
	if err != nil {
		t.Fatalf("open second envd connect stream failed: %v", err)
	}
	defer secondStream.close()

	secondDone := make(chan error, 1)
	go func() {
		_, waitErr := waitEnvdPtyStream(secondStream, nil, nil, nil)
		secondDone <- waitErr
	}()

	t.Logf("created PTY pid=%d with concurrent start+connect streams; waiting 40s", pid)
	time.Sleep(40 * time.Second)

	thirdCtx, thirdCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer thirdCancel()
	thirdStream, err := openEnvdPtyConnectStream(thirdCtx, connectRoute, pid)
	if err != nil {
		t.Fatalf("third connect after 40s idle failed: %v", err)
	}
	thirdStream.close()

	t.Logf("third connect after 40s idle succeeded for pid=%d", pid)

	startCancel()
	secondCancel()
	select {
	case waitErr := <-startDone:
		t.Logf("start stream closed: %v", waitErr)
	case <-time.After(3 * time.Second):
	}
	select {
	case waitErr := <-secondDone:
		t.Logf("second stream closed: %v", waitErr)
	case <-time.After(3 * time.Second):
	}
}
