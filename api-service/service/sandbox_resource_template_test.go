package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	sandboxtemplate "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go/template"
)

type fakeSandboxTemplateClient struct {
	templates               map[string]*sandboxtemplate.TemplateInfo
	createCalls             []sandboxtemplate.CreateTemplateOpts
	statusChangeCalls       []sandboxtemplate.TemplateStatus
	deleteCalls             []string
	createErr               error
	readyAfterStatusChanges int
}

func newFakeSandboxTemplateClient() *fakeSandboxTemplateClient {
	return &fakeSandboxTemplateClient{
		templates: make(map[string]*sandboxtemplate.TemplateInfo),
	}
}

func (f *fakeSandboxTemplateClient) GetTemplate(name string) (*sandboxtemplate.TemplateInfo, error) {
	info, ok := f.templates[name]
	if !ok {
		return nil, fmt.Errorf("template %q not found", name)
	}
	cloned := *info
	return &cloned, nil
}

func (f *fakeSandboxTemplateClient) ChangeTemplateStatus(name string, status sandboxtemplate.TemplateStatus) error {
	f.statusChangeCalls = append(f.statusChangeCalls, status)
	if info, ok := f.templates[name]; ok {
		info.Status = status
		if f.readyAfterStatusChanges > 0 && len(f.statusChangeCalls) >= f.readyAfterStatusChanges {
			if info.EcpStatus == nil {
				info.EcpStatus = &sandboxtemplate.TemplateEcpStatus{}
			}
			info.EcpStatus.Ready = true
			info.EcpStatus.WarmSizeAvailable = int(info.WarmUpReplica)
			if info.EcpStatus.WarmSizeAvailable <= 0 {
				info.EcpStatus.WarmSizeAvailable = int(defaultSandboxTemplateWarmUpReplica)
			}
		}
	}
	return nil
}

func (f *fakeSandboxTemplateClient) DeleteTemplate(name string) error {
	f.deleteCalls = append(f.deleteCalls, name)
	if _, ok := f.templates[name]; !ok {
		return fmt.Errorf("template %q not found", name)
	}
	delete(f.templates, name)
	return nil
}

func (f *fakeSandboxTemplateClient) CreateTemplate(opts sandboxtemplate.CreateTemplateOpts) (*sandboxtemplate.TemplateInfo, error) {
	if f.createErr != nil {
		return nil, f.createErr
	}

	f.createCalls = append(f.createCalls, opts)
	info := &sandboxtemplate.TemplateInfo{
		TemplateName:    opts.Name,
		RefImage:        opts.RefImage,
		CpuCount:        opts.CpuCount,
		MemoryMb:        opts.MemoryMb,
		Port:            opts.Port,
		HealthCheckPort: opts.HealthCheckPort,
		WarmUpReplica:   opts.WarmUpReplica,
		TtlSeconds:      opts.TtlSeconds,
		EcpStatus: &sandboxtemplate.TemplateEcpStatus{
			Ready:             true,
			WarmSizeDesired:   int(opts.WarmUpReplica),
			WarmSizeAvailable: int(opts.WarmUpReplica),
		},
	}
	f.templates[opts.Name] = info

	cloned := *info
	return &cloned, nil
}

func TestParseSandboxCPUCount(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		raw      string
		expected int32
		wantErr  bool
	}{
		{raw: "2", expected: 2},
		{raw: "4C", expected: 4},
		{raw: "8c", expected: 8},
		{raw: "0", wantErr: true},
		{raw: "0.5C", wantErr: true},
		{raw: "", wantErr: true},
	}

	for _, tc := range testCases {
		tc := tc
		t.Run(tc.raw, func(t *testing.T) {
			t.Parallel()

			got, err := ParseSandboxCPUCount(tc.raw)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q", tc.raw)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error for %q: %v", tc.raw, err)
			}
			if got != tc.expected {
				t.Fatalf("expected %d, got %d", tc.expected, got)
			}
		})
	}
}

func TestParseSandboxMemoryMB(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		raw      string
		expected int32
		wantErr  bool
	}{
		{raw: "512Mi", expected: 512},
		{raw: "4Gi", expected: 4096},
		{raw: "2G", expected: 2048},
		{raw: "256M", expected: 256},
		{raw: "0", wantErr: true},
		{raw: "", wantErr: true},
		{raw: "bad", wantErr: true},
	}

	for _, tc := range testCases {
		tc := tc
		t.Run(tc.raw, func(t *testing.T) {
			t.Parallel()

			got, err := ParseSandboxMemoryMB(tc.raw)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for %q", tc.raw)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error for %q: %v", tc.raw, err)
			}
			if got != tc.expected {
				t.Fatalf("expected %d, got %d", tc.expected, got)
			}
		})
	}
}

func TestSandboxTemplateServiceCreateTemplateAppliesDefaults(t *testing.T) {
	t.Parallel()

	fakeClient := newFakeSandboxTemplateClient()
	svc := &SandboxTemplateService{
		clientFactory: func() (sandboxTemplateClient, error) {
			return fakeClient, nil
		},
	}

	info, err := svc.CreateTemplate(SandboxTemplateCreateSpec{
		Name:     "custom-template",
		RefImage: "harbor.example.com/custom:1.0.0",
		CPU:      "2C",
		Memory:   "4Gi",
	})
	if err != nil {
		t.Fatalf("CreateTemplate returned error: %v", err)
	}

	if len(fakeClient.createCalls) != 1 {
		t.Fatalf("expected 1 create call, got %d", len(fakeClient.createCalls))
	}

	createOpts := fakeClient.createCalls[0]
	if createOpts.CpuCount != 2 {
		t.Fatalf("expected cpuCount=2, got %d", createOpts.CpuCount)
	}
	if createOpts.MemoryMb != 4096 {
		t.Fatalf("expected memoryMb=4096, got %d", createOpts.MemoryMb)
	}
	if createOpts.Port != defaultSandboxTemplatePort {
		t.Fatalf("expected default port %d, got %d", defaultSandboxTemplatePort, createOpts.Port)
	}
	if createOpts.HealthCheckPort != defaultSandboxTemplatePort {
		t.Fatalf("expected default health check port %d, got %d", defaultSandboxTemplatePort, createOpts.HealthCheckPort)
	}
	if createOpts.WarmUpReplica != defaultSandboxTemplateWarmUpReplica {
		t.Fatalf("expected default warmUpReplica=%d, got %d", defaultSandboxTemplateWarmUpReplica, createOpts.WarmUpReplica)
	}
	if createOpts.TtlSeconds != 0 {
		t.Fatalf("expected ttlSeconds=0, got %d", createOpts.TtlSeconds)
	}
	if info.TemplateName != "custom-template" {
		t.Fatalf("expected template name custom-template, got %q", info.TemplateName)
	}
}

func TestSandboxTemplateServiceCreateTemplateValidatesInputs(t *testing.T) {
	t.Parallel()

	svc := &SandboxTemplateService{
		clientFactory: func() (sandboxTemplateClient, error) {
			return newFakeSandboxTemplateClient(), nil
		},
	}

	testCases := []SandboxTemplateCreateSpec{
		{RefImage: "harbor.example.com/custom:1.0.0", CPU: "2C", Memory: "4Gi"},
		{Name: "custom-template", CPU: "2C", Memory: "4Gi"},
		{Name: "custom-template", RefImage: "harbor.example.com/custom:1.0.0", CPU: "bad", Memory: "4Gi"},
		{Name: "custom-template", RefImage: "harbor.example.com/custom:1.0.0", CPU: "2C", Memory: "bad"},
		{Name: "custom-template", RefImage: "harbor.example.com/custom:1.0.0", CPU: "2C", Memory: "4Gi", WarmUpReplica: -1},
		{Name: "custom-template", RefImage: "harbor.example.com/custom:1.0.0", CPU: "2C", Memory: "4Gi", TTLSeconds: -1},
	}

	for _, tc := range testCases {
		if _, err := svc.CreateTemplate(tc); err == nil {
			t.Fatalf("expected validation error for %#v", tc)
		}
	}
}

func TestSandboxTemplateServiceGetTemplate(t *testing.T) {
	t.Parallel()

	fakeClient := newFakeSandboxTemplateClient()
	fakeClient.templates["custom-template"] = &sandboxtemplate.TemplateInfo{
		TemplateName:    "custom-template",
		RefImage:        "harbor.example.com/custom:1.0.0",
		CpuCount:        2,
		MemoryMb:        4096,
		Port:            defaultSandboxTemplatePort,
		HealthCheckPort: defaultSandboxTemplatePort,
		WarmUpReplica:   1,
		EcpStatus: &sandboxtemplate.TemplateEcpStatus{
			Ready:             true,
			WarmSizeDesired:   1,
			WarmSizeAvailable: 1,
		},
	}

	svc := &SandboxTemplateService{
		clientFactory: func() (sandboxTemplateClient, error) {
			return fakeClient, nil
		},
	}

	info, err := svc.GetTemplate("custom-template")
	if err != nil {
		t.Fatalf("GetTemplate returned error: %v", err)
	}
	if info.TemplateName != "custom-template" {
		t.Fatalf("expected template custom-template, got %q", info.TemplateName)
	}
}

func TestSandboxTemplateServiceEnsureTemplateActiveWaitsUntilReady(t *testing.T) {
	t.Parallel()

	fakeClient := newFakeSandboxTemplateClient()
	fakeClient.templates["auto-template"] = &sandboxtemplate.TemplateInfo{
		TemplateName:  "auto-template",
		RefImage:      "harbor.example.com/custom:1.0.0",
		WarmUpReplica: 1,
		EcpStatus: &sandboxtemplate.TemplateEcpStatus{
			Ready:             true,
			WarmSizeAvailable: 1,
		},
	}
	svc := &SandboxTemplateService{
		clientFactory: func() (sandboxTemplateClient, error) {
			return fakeClient, nil
		},
	}

	info, err := svc.EnsureTemplateActive(context.Background(), "auto-template")
	if err != nil {
		t.Fatalf("EnsureTemplateActive returned error: %v", err)
	}
	if info.TemplateName != "auto-template" {
		t.Fatalf("expected auto-template, got %q", info.TemplateName)
	}
	if len(fakeClient.statusChangeCalls) != 0 {
		t.Fatalf("expected no status changes for ready template, got %d", len(fakeClient.statusChangeCalls))
	}
}

func TestSandboxTemplateServiceWaitTemplateReadyWithRecoveryReactivatesStuckTemplate(t *testing.T) {
	t.Parallel()

	fakeClient := newFakeSandboxTemplateClient()
	fakeClient.readyAfterStatusChanges = 2
	fakeClient.templates["stuck-template"] = &sandboxtemplate.TemplateInfo{
		TemplateName:  "stuck-template",
		RefImage:      "harbor.example.com/custom:1.0.0",
		Status:        sandboxtemplate.TemplateStatusActive,
		WarmUpReplica: 1,
		EcpStatus: &sandboxtemplate.TemplateEcpStatus{
			Ready:             false,
			WarmSizeAvailable: 0,
		},
	}
	svc := &SandboxTemplateService{
		clientFactory: func() (sandboxTemplateClient, error) {
			return fakeClient, nil
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	info, err := svc.WaitTemplateReadyWithRecovery(ctx, "stuck-template", SandboxTemplateReadyWaitOptions{
		InitialBackoff:      time.Millisecond,
		MaxBackoff:          time.Millisecond,
		RecoveryAfter:       time.Millisecond,
		MaxRecoveryAttempts: 1,
	})
	if err != nil {
		t.Fatalf("WaitTemplateReadyWithRecovery returned error: %v", err)
	}
	if info.TemplateName != "stuck-template" {
		t.Fatalf("expected stuck-template, got %q", info.TemplateName)
	}
	expected := []sandboxtemplate.TemplateStatus{
		sandboxtemplate.TemplateStatusDeactivated,
		sandboxtemplate.TemplateStatusActive,
	}
	if len(fakeClient.statusChangeCalls) != len(expected) {
		t.Fatalf("expected recovery status changes %#v, got %#v", expected, fakeClient.statusChangeCalls)
	}
	for i := range expected {
		if fakeClient.statusChangeCalls[i] != expected[i] {
			t.Fatalf("expected recovery status changes %#v, got %#v", expected, fakeClient.statusChangeCalls)
		}
	}
}

func TestSandboxTemplateServiceWaitTemplateReadyWithRecoveryDeletedTemplateFailsWithoutRecovery(t *testing.T) {
	t.Parallel()

	fakeClient := newFakeSandboxTemplateClient()
	fakeClient.templates["deleted-template"] = &sandboxtemplate.TemplateInfo{
		TemplateName:  "deleted-template",
		Status:        sandboxtemplate.TemplateStatusDeleted,
		WarmUpReplica: 1,
		EcpStatus: &sandboxtemplate.TemplateEcpStatus{
			Ready: false,
		},
	}
	svc := &SandboxTemplateService{
		clientFactory: func() (sandboxTemplateClient, error) {
			return fakeClient, nil
		},
	}

	_, err := svc.WaitTemplateReadyWithRecovery(context.Background(), "deleted-template", SandboxTemplateReadyWaitOptions{
		InitialBackoff:      time.Millisecond,
		MaxBackoff:          time.Millisecond,
		RecoveryAfter:       time.Millisecond,
		MaxRecoveryAttempts: 1,
	})
	if err == nil {
		t.Fatalf("expected deleted template error")
	}
	if len(fakeClient.statusChangeCalls) != 0 {
		t.Fatalf("expected no recovery status changes, got %#v", fakeClient.statusChangeCalls)
	}
}

func TestSandboxTemplateServiceDeleteTemplateAfterDeactivate(t *testing.T) {
	t.Parallel()

	fakeClient := newFakeSandboxTemplateClient()
	fakeClient.templates["custom-template"] = &sandboxtemplate.TemplateInfo{
		TemplateName: "custom-template",
		Status:       sandboxtemplate.TemplateStatusActive,
	}
	svc := &SandboxTemplateService{
		clientFactory: func() (sandboxTemplateClient, error) {
			return fakeClient, nil
		},
	}

	if err := svc.DeleteTemplateAfterDeactivate("custom-template"); err != nil {
		t.Fatalf("DeleteTemplateAfterDeactivate returned error: %v", err)
	}
	if len(fakeClient.statusChangeCalls) != 1 || fakeClient.statusChangeCalls[0] != sandboxtemplate.TemplateStatusDeactivated {
		t.Fatalf("expected deactivation before delete, got %#v", fakeClient.statusChangeCalls)
	}
	if len(fakeClient.deleteCalls) != 1 || fakeClient.deleteCalls[0] != "custom-template" {
		t.Fatalf("expected template delete call, got %#v", fakeClient.deleteCalls)
	}
	if _, ok := fakeClient.templates["custom-template"]; ok {
		t.Fatalf("expected template to be removed from fake client")
	}
}

func TestSandboxTemplateServiceDeleteTemplateAfterDeactivateIgnoresMissingTemplate(t *testing.T) {
	t.Parallel()

	fakeClient := newFakeSandboxTemplateClient()
	svc := &SandboxTemplateService{
		clientFactory: func() (sandboxTemplateClient, error) {
			return fakeClient, nil
		},
	}

	if err := svc.DeleteTemplateAfterDeactivate("missing-template"); err != nil {
		t.Fatalf("DeleteTemplateAfterDeactivate should ignore missing template, got: %v", err)
	}
	if len(fakeClient.statusChangeCalls) != 0 || len(fakeClient.deleteCalls) != 0 {
		t.Fatalf("expected no lifecycle calls for missing template, status=%#v delete=%#v", fakeClient.statusChangeCalls, fakeClient.deleteCalls)
	}
}

func TestSandboxTemplateReady(t *testing.T) {
	t.Parallel()

	if SandboxTemplateReady(nil) {
		t.Fatalf("nil template should not be ready")
	}

	ready := &sandboxtemplate.TemplateInfo{
		WarmUpReplica: 2,
		EcpStatus: &sandboxtemplate.TemplateEcpStatus{
			Ready:             true,
			WarmSizeAvailable: 2,
		},
	}
	if !SandboxTemplateReady(ready) {
		t.Fatalf("expected template to be ready")
	}

	notReady := &sandboxtemplate.TemplateInfo{
		WarmUpReplica: 2,
		EcpStatus: &sandboxtemplate.TemplateEcpStatus{
			Ready:             true,
			WarmSizeAvailable: 1,
		},
	}
	if SandboxTemplateReady(notReady) {
		t.Fatalf("expected template to be not ready")
	}
}
