package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	sandbox "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go"
)

const (
	realEnvAPIBaseIdleInput = "https://compass.llm.test.shopee.io/aenv-api-service"
	realEnvNameIdleInput    = "sweb-0b01001001-1776-spectree-64-sandbox"
)

type lockedStringBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedStringBuffer) Append(s string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, _ = b.buf.WriteString(s)
}

func (b *lockedStringBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func loadLocalSandboxConfigIdleInput(t *testing.T) (apiKey, apiURL string) {
	t.Helper()

	data, err := os.ReadFile("../config.json")
	if err != nil {
		t.Skipf("config.json not found, skipping idle PTY input e2e test: %v", err)
	}

	var cfg struct {
		Sandbox struct {
			APIKey string `json:"api_key"`
			APIURL string `json:"api_url"`
		} `json:"sandbox"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Skipf("failed to parse config.json, skipping idle PTY input e2e test: %v", err)
	}
	if cfg.Sandbox.APIKey == "" {
		t.Skip("sandbox api_key not configured, skipping idle PTY input e2e test")
	}
	return cfg.Sandbox.APIKey, cfg.Sandbox.APIURL
}

func requireIdleInputE2EEnabled(t *testing.T) {
	t.Helper()
	if os.Getenv("PTY_REAL_ENV_E2E") != "1" {
		t.Skip("set PTY_REAL_ENV_E2E=1 to run real-env PTY idle input diagnostics")
	}
}

func createRealEnvInstanceIdleInput(t *testing.T) string {
	t.Helper()

	body := map[string]any{
		"envName": realEnvNameIdleInput,
		"ttl":     "10m",
		"owner":   "pty-idle-input-test",
	}
	payload, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal create request failed: %v", err)
	}

	resp, err := http.Post(realEnvAPIBaseIdleInput+"/env-instance", "application/json", bytes.NewReader(payload))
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

func waitRealEnvRunningIdleInput(t *testing.T, instanceID string) {
	t.Helper()

	client := &http.Client{Timeout: 15 * time.Second}
	deadline := time.Now().Add(3 * time.Minute)
	for time.Now().Before(deadline) {
		resp, err := client.Get(realEnvAPIBaseIdleInput + "/env-instance/" + instanceID)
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

func deleteRealEnvInstanceIdleInput(t *testing.T, instanceID string) {
	t.Helper()

	req, err := http.NewRequest(http.MethodDelete, realEnvAPIBaseIdleInput+"/env-instance/"+instanceID, nil)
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

func normalizeRealEnvSecureBaseURLIdleInput(raw string) string {
	if strings.HasPrefix(raw, "https://") || strings.HasPrefix(raw, "http://") {
		return raw
	}
	return "https://" + raw
}

func waitForOutputMarker(t *testing.T, buf *lockedStringBuffer, marker string, timeout time.Duration) string {
	t.Helper()

	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		output := buf.String()
		if strings.Contains(output, marker) {
			return output
		}
		time.Sleep(200 * time.Millisecond)
	}

	output := buf.String()
	t.Fatalf("timed out waiting for marker %q; current output=%q", marker, output)
	return ""
}

func sendIdlePtyCommand(t *testing.T, ctx context.Context, sb sandbox.Sandbox, pid uint32, command, marker string) {
	t.Helper()

	payload := fmt.Sprintf("%s\nprintf '\\n%s:$?\\n'\n", command, marker)
	if err := sb.Commands().SendPtyInput(ctx, pid, []byte(payload)); err != nil {
		t.Fatalf("SendPtyInput(%q) failed for pid=%d: %v", command, pid, err)
	}
}

func TestSendPtyInputAfterIdleOnRealEnv(t *testing.T) {
	requireIdleInputE2EEnabled(t)

	apiKey, apiURL := loadLocalSandboxConfigIdleInput(t)

	instanceID := createRealEnvInstanceIdleInput(t)
	t.Logf("created real env instance for idle input test: %s", instanceID)
	defer deleteRealEnvInstanceIdleInput(t, instanceID)

	waitRealEnvRunningIdleInput(t, instanceID)

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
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

	handle, err := sb.Commands().CreatePty(ctx, sandbox.PtySize{
		Cols: 120,
		Rows: 40,
	}, sandbox.CommandCreatePtyOpts{
		User: "user",
		Cwd:  "/tmp",
	})
	if err != nil {
		t.Fatalf("CreatePty failed: %v", err)
	}

	var stdoutBuf lockedStringBuffer
	var stderrBuf lockedStringBuffer
	waitDone := make(chan struct {
		result *sandbox.CommandResult
		err    error
	}, 1)
	go func() {
		result, waitErr := handle.Wait(stdoutBuf.Append, stderrBuf.Append)
		waitDone <- struct {
			result *sandbox.CommandResult
			err    error
		}{result: result, err: waitErr}
	}()

	const firstMarker = "__IDLE_INPUT_FIRST__"
	const secondMarker = "__IDLE_INPUT_SECOND__"

	sendIdlePtyCommand(t, ctx, sb, handle.PID, "ls", firstMarker)
	waitForOutputMarker(t, &stdoutBuf, firstMarker, 20*time.Second)

	t.Logf("first ls completed for pid=%d; idling 40s before second input", handle.PID)
	time.Sleep(40 * time.Second)

	sendIdlePtyCommand(t, ctx, sb, handle.PID, "ls", secondMarker)
	output := waitForOutputMarker(t, &stdoutBuf, secondMarker, 20*time.Second)
	t.Logf("second ls marker observed for pid=%d; output size=%d", handle.PID, len(output))

	sendIdlePtyCommand(t, ctx, sb, handle.PID, "exit", "__IDLE_INPUT_EXIT__")

	select {
	case done := <-waitDone:
		if done.err != nil {
			t.Fatalf("PTY wait failed: %v; stdout=%q stderr=%q", done.err, stdoutBuf.String(), stderrBuf.String())
		}
		if done.result == nil {
			t.Fatalf("PTY wait returned nil result; stdout=%q stderr=%q", stdoutBuf.String(), stderrBuf.String())
		}
		if done.result.ExitCode != 0 {
			t.Fatalf("PTY exited with code %d; stdout=%q stderr=%q", done.result.ExitCode, stdoutBuf.String(), stderrBuf.String())
		}
	case <-time.After(20 * time.Second):
		t.Fatalf("timed out waiting for PTY exit; stdout=%q stderr=%q", stdoutBuf.String(), stderrBuf.String())
	}
}

func TestSendPtyInputAfterIdleOnRealEnvWithDualAttach(t *testing.T) {
	requireIdleInputE2EEnabled(t)

	apiKey, apiURL := loadLocalSandboxConfigIdleInput(t)

	instanceID := createRealEnvInstanceIdleInput(t)
	t.Logf("created real env instance for dual-attach idle input test: %s", instanceID)
	defer deleteRealEnvInstanceIdleInput(t, instanceID)

	waitRealEnvRunningIdleInput(t, instanceID)

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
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
	connectRoute, err := resolveEnvdRoute(routeContext, "/process.Process/Connect")
	if err != nil {
		t.Fatalf("resolve connect route failed: %v", err)
	}

	startCtx, startCancel := context.WithCancel(context.Background())
	defer startCancel()
	startStream, pid, err := openEnvdPtyStartStream(startCtx, startRoute, "user", "/tmp", 120, 40)
	if err != nil {
		t.Fatalf("open envd start stream failed: %v", err)
	}
	defer startStream.close()

	connectCtx, connectCancel := context.WithCancel(context.Background())
	defer connectCancel()
	connectStream, err := openEnvdPtyConnectStream(connectCtx, connectRoute, pid)
	if err != nil {
		t.Fatalf("open envd connect stream failed: %v", err)
	}
	defer connectStream.close()

	startDone := make(chan error, 1)
	var stdoutBuf lockedStringBuffer
	go func() {
		_, waitErr := waitEnvdPtyStream(startStream, stdoutBuf.Append, nil, nil)
		startDone <- waitErr
	}()

	connectDone := make(chan error, 1)
	go func() {
		_, waitErr := waitEnvdPtyStream(connectStream, stdoutBuf.Append, nil, nil)
		connectDone <- waitErr
	}()

	const firstMarker = "__DUAL_ATTACH_FIRST__"
	const secondMarker = "__DUAL_ATTACH_SECOND__"

	sendIdlePtyCommand(t, ctx, sb, pid, "ls", firstMarker)
	waitForOutputMarker(t, &stdoutBuf, firstMarker, 20*time.Second)

	t.Logf("dual attach active for pid=%d; idling 40s before second input", pid)
	time.Sleep(40 * time.Second)

	sendIdlePtyCommand(t, ctx, sb, pid, "ls", secondMarker)
	waitForOutputMarker(t, &stdoutBuf, secondMarker, 20*time.Second)
	t.Logf("second ls succeeded after idle with dual attach for pid=%d", pid)

	sendIdlePtyCommand(t, ctx, sb, pid, "exit", "__DUAL_ATTACH_EXIT__")

	startCancel()
	connectCancel()

	select {
	case waitErr := <-startDone:
		t.Logf("start stream closed: %v", waitErr)
	case <-time.After(5 * time.Second):
		t.Log("start stream did not close within 5s after cancellation")
	}
	select {
	case waitErr := <-connectDone:
		t.Logf("connect stream closed: %v", waitErr)
	case <-time.After(5 * time.Second):
		t.Log("connect stream did not close within 5s after cancellation")
	}
}
