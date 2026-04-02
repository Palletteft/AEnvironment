package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	sandbox "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go"
)

const DefaultSandboxReadinessProbeInterval = time.Second

type SandboxReadinessProbe func(ctx context.Context, sb sandbox.Sandbox, pollInterval time.Duration) error

type sandboxReadinessOps struct {
	isRunning  func(context.Context) (bool, error)
	runCommand func(context.Context) (*sandbox.CommandResult, error)
	pathExists func(context.Context) (bool, error)
}

func WaitForSandboxReady(ctx context.Context, sb sandbox.Sandbox) error {
	return WaitForSandboxReadyWithPollInterval(ctx, sb, DefaultSandboxReadinessProbeInterval)
}

func WaitForSandboxReadyWithPollInterval(ctx context.Context, sb sandbox.Sandbox, pollInterval time.Duration) error {
	if sb == nil {
		return fmt.Errorf("sandbox SDK client is nil")
	}
	commands := sb.Commands()
	if commands == nil {
		return fmt.Errorf("sandbox command client is nil")
	}
	files := sb.Files()
	if files == nil {
		return fmt.Errorf("sandbox filesystem client is nil")
	}

	return waitForSandboxReadiness(ctx, sandboxReadinessOps{
		isRunning: sb.IsRunning,
		runCommand: func(ctx context.Context) (*sandbox.CommandResult, error) {
			return commands.Run(ctx, "true", sandbox.CommandRunOpts{User: sandbox.DefaultUsername})
		},
		pathExists: func(ctx context.Context) (bool, error) {
			return files.Exists(ctx, "/tmp", sandbox.DefaultUsername)
		},
	}, pollInterval)
}

func waitForSandboxReadiness(ctx context.Context, ops sandboxReadinessOps, pollInterval time.Duration) error {
	if ops.isRunning == nil || ops.runCommand == nil || ops.pathExists == nil {
		return fmt.Errorf("sandbox readiness probe is incomplete")
	}
	if pollInterval <= 0 {
		pollInterval = DefaultSandboxReadinessProbeInterval
	}

	var lastErr error
	for {
		lastErr = runSandboxReadinessProbe(ctx, ops)
		if lastErr == nil {
			return nil
		}

		if err := ctx.Err(); err != nil {
			return fmt.Errorf("%w: last sandbox readiness probe failed: %v", err, lastErr)
		}

		timer := time.NewTimer(pollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("%w: last sandbox readiness probe failed: %v", ctx.Err(), lastErr)
		case <-timer.C:
		}
	}
}

func runSandboxReadinessProbe(ctx context.Context, ops sandboxReadinessOps) error {
	running, err := ops.isRunning(ctx)
	if err != nil {
		return fmt.Errorf("envd health probe failed: %w", err)
	}
	if !running {
		return fmt.Errorf("sandbox reported not running")
	}

	result, err := ops.runCommand(ctx)
	if err != nil {
		return fmt.Errorf("command probe failed: %w", err)
	}
	if result == nil {
		return fmt.Errorf("command probe returned nil result")
	}
	if result.ExitCode != 0 {
		detail := strings.TrimSpace(result.Stderr)
		if detail == "" {
			detail = strings.TrimSpace(result.Stdout)
		}
		if detail != "" {
			return fmt.Errorf("command probe exited with %d: %s", result.ExitCode, detail)
		}
		return fmt.Errorf("command probe exited with %d", result.ExitCode)
	}

	exists, err := ops.pathExists(ctx)
	if err != nil {
		return fmt.Errorf("filesystem probe failed: %w", err)
	}
	if !exists {
		return fmt.Errorf("filesystem probe path /tmp not found")
	}

	return nil
}
