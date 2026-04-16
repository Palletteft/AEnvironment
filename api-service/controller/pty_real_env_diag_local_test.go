package controller

import (
	"context"
	"strings"
	"testing"
	"time"

	sandbox "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go"
)

func TestDiagnoseRealEnvShellIdleConfig(t *testing.T) {
	apiKey, apiURL := loadLocalSandboxConfigRealEnv(t)

	instanceID := createRealEnvInstance(t)
	t.Logf("created real env instance for diagnostics: %s", instanceID)
	defer deleteRealEnvInstance(t, instanceID)

	waitRealEnvRunning(t, instanceID)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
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

	cmd := strings.Join([]string{
		"echo '=== env ==='",
		"echo TMOUT=${TMOUT-unset}",
		"echo '=== readonly ==='",
		"readonly -p 2>/dev/null | grep TMOUT || true",
		"echo '=== declare ==='",
		"declare -p TMOUT 2>/dev/null || true",
		"echo '=== grep configs ==='",
		"grep -R -n 'TMOUT' /etc/profile /etc/bash.bashrc /etc/profile.d \"$HOME/.bashrc\" \"$HOME/.profile\" 2>/dev/null || true",
	}, " && ")

	res, err := sb.Commands().Run(ctx, cmd, sandbox.CommandRunOpts{
		User: "user",
		Cwd:  "/tmp",
	})
	if err != nil {
		t.Fatalf("diagnostic command failed: %v", err)
	}

	t.Logf("diagnostic stdout:\n%s", res.Stdout)
	t.Logf("diagnostic stderr:\n%s", res.Stderr)
	t.Logf("exit code: %d", res.ExitCode)
}
