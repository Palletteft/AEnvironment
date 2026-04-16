package controller

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sandbox "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go"
)

func runPSForPID(t *testing.T, ctx context.Context, sb sandbox.Sandbox, pid uint32) string {
	t.Helper()
	cmd := fmt.Sprintf(strings.Join([]string{
		"TARGET_PPID=$(ps -o ppid= -p %[1]d 2>/dev/null | tr -d ' ')",
		"echo '=== proc ==='",
		"ps -o pid=,ppid=,pgid=,sid=,stat=,tty=,cmd= -p %[1]d${TARGET_PPID:+,$TARGET_PPID} || true",
		"echo '=== tty pts/0 ==='",
		"ps -o pid=,ppid=,pgid=,sid=,stat=,tty=,cmd= -t pts/0 || true",
		"echo '=== /proc status ==='",
		"cat /proc/%[1]d/status 2>/dev/null | egrep '^(Name|State|Pid|PPid|Tgid|NSpid|SigPnd|ShdPnd|SigBlk|SigIgn|SigCgt):' || true",
	}, " ; "), pid)
	res, err := sb.Commands().Run(ctx, cmd, sandbox.CommandRunOpts{
		User: "user",
		Cwd:  "/tmp",
	})
	if err != nil {
		return fmt.Sprintf("ps error: %v", err)
	}
	return res.Stdout
}

func TestDiagnoseRealEnvPtyProcessLifecycle(t *testing.T) {
	apiKey, apiURL := loadLocalSandboxConfigRealEnv(t)

	instanceID := createRealEnvInstance(t)
	t.Logf("created real env instance for ps diagnostics: %s", instanceID)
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
	defer startCancel()
	startStream, pid, err := openEnvdPtyStartStream(startCtx, startRoute, "user", "/tmp", 120, 40)
	if err != nil {
		t.Fatalf("open envd start stream on real env failed: %v", err)
	}
	defer startStream.close()

	var keepaliveCount atomic.Int32
	startDone := make(chan error, 1)
	go func() {
		_, waitErr := waitEnvdPtyStream(startStream, nil, nil, func() {
			keepaliveCount.Add(1)
		})
		startDone <- waitErr
	}()

	t.Logf("tracking real env PTY pid=%d", pid)
	for i := 0; i < 6; i++ {
		select {
		case waitErr := <-startDone:
			t.Logf("t=%02ds start stream closed early: %v", i*10, waitErr)
		default:
		}
		snapshot := runPSForPID(t, ctx, sb, pid)
		t.Logf("t=%02ds keepalives=%d ps snapshot:\n%s", i*10, keepaliveCount.Load(), snapshot)
		time.Sleep(10 * time.Second)
	}

	startCancel()
	select {
	case waitErr := <-startDone:
		t.Logf("start stream closed: %v", waitErr)
	case <-time.After(5 * time.Second):
		t.Log("start stream did not close within 5s after cancellation")
	}
}
