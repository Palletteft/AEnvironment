package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	sandbox "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go"
)

func TestWaitForSandboxReadinessRetriesUntilSuccess(t *testing.T) {
	t.Parallel()

	attempts := 0
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	err := waitForSandboxReadiness(ctx, sandboxReadinessOps{
		isRunning: func(context.Context) (bool, error) {
			attempts++
			return attempts >= 3, nil
		},
		runCommand: func(context.Context) (*sandbox.CommandResult, error) {
			return &sandbox.CommandResult{ExitCode: 0}, nil
		},
		pathExists: func(context.Context) (bool, error) {
			return true, nil
		},
	}, time.Millisecond)
	if err != nil {
		t.Fatalf("expected readiness probe to succeed, got %v", err)
	}
	if attempts != 3 {
		t.Fatalf("expected 3 readiness attempts, got %d", attempts)
	}
}

func TestWaitForSandboxReadinessReturnsLastProbeErrorOnTimeout(t *testing.T) {
	t.Parallel()

	attempts := 0
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Millisecond)
	defer cancel()

	err := waitForSandboxReadiness(ctx, sandboxReadinessOps{
		isRunning: func(context.Context) (bool, error) {
			return true, nil
		},
		runCommand: func(context.Context) (*sandbox.CommandResult, error) {
			attempts++
			return nil, errors.New("command backend 500")
		},
		pathExists: func(context.Context) (bool, error) {
			return true, nil
		},
	}, time.Millisecond)
	if err == nil {
		t.Fatal("expected readiness probe to fail on timeout")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline exceeded, got %v", err)
	}
	if !strings.Contains(err.Error(), "command backend 500") {
		t.Fatalf("expected last probe error in message, got %v", err)
	}
	if attempts == 0 {
		t.Fatal("expected command probe to run at least once")
	}
}

func TestRunSandboxReadinessProbeReportsCommandExit(t *testing.T) {
	t.Parallel()

	err := runSandboxReadinessProbe(context.Background(), sandboxReadinessOps{
		isRunning: func(context.Context) (bool, error) {
			return true, nil
		},
		runCommand: func(context.Context) (*sandbox.CommandResult, error) {
			return &sandbox.CommandResult{
				ExitCode: 13,
				Stderr:   "permission denied",
			}, nil
		},
		pathExists: func(context.Context) (bool, error) {
			return true, nil
		},
	})
	if err == nil {
		t.Fatal("expected command exit to fail readiness probe")
	}
	if !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("expected stderr in readiness error, got %v", err)
	}
}
