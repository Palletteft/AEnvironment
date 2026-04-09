package service

import (
	"fmt"
	"sync"
	"testing"
	"time"

	backend "envhub/models"
	sandboxtemplate "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go/template"
)

type fakeSandboxTemplateClient struct {
	mu          sync.Mutex
	templates   map[string]*sandboxtemplate.TemplateInfo
	createCalls int
}

func newFakeSandboxTemplateClient(base *sandboxtemplate.TemplateInfo) *fakeSandboxTemplateClient {
	return &fakeSandboxTemplateClient{
		templates: map[string]*sandboxtemplate.TemplateInfo{
			base.TemplateName: base,
		},
	}
}

func (f *fakeSandboxTemplateClient) GetTemplate(name string) (*sandboxtemplate.TemplateInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	info, ok := f.templates[name]
	if !ok {
		return nil, fmt.Errorf("template %s not found", name)
	}
	cloned := *info
	return &cloned, nil
}

func (f *fakeSandboxTemplateClient) CreateTemplate(opts sandboxtemplate.CreateTemplateOpts) (*sandboxtemplate.TemplateInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if _, exists := f.templates[opts.Name]; exists {
		return nil, fmt.Errorf("template %s already exists", opts.Name)
	}
	f.createCalls++
	time.Sleep(10 * time.Millisecond)

	info := &sandboxtemplate.TemplateInfo{
		TemplateName:    opts.Name,
		Version:         "v0",
		VersionNum:      0,
		RefImage:        opts.RefImage,
		CpuCount:        opts.CpuCount,
		MemoryMb:        opts.MemoryMb,
		Port:            opts.Port,
		HealthCheckPort: opts.HealthCheckPort,
		WarmUpReplica:   opts.WarmUpReplica,
		TtlSeconds:      opts.TtlSeconds,
	}
	f.templates[opts.Name] = info
	cloned := *info
	return &cloned, nil
}

func testBaseTemplateInfo() *sandboxtemplate.TemplateInfo {
	return &sandboxtemplate.TemplateInfo{
		TemplateName:    "base",
		Version:         "v3",
		VersionNum:      3,
		RefImage:        "harbor.example.com/base:v1.2.3",
		CpuCount:        1,
		MemoryMb:        2048,
		Port:            49999,
		HealthCheckPort: 49999,
		TtlSeconds:      300,
	}
}

func TestParseSandboxCPUCount(t *testing.T) {
	cases := []struct {
		raw      string
		expected int32
		wantErr  bool
	}{
		{raw: "2", expected: 2},
		{raw: "2C", expected: 2},
		{raw: "2c", expected: 2},
		{raw: "0.5C", wantErr: true},
		{raw: "0", wantErr: true},
	}

	for _, tc := range cases {
		got, err := ParseSandboxCPUCount(tc.raw)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("cpu=%q: expected error, got nil", tc.raw)
			}
			continue
		}
		if err != nil {
			t.Fatalf("cpu=%q: unexpected error: %v", tc.raw, err)
		}
		if got != tc.expected {
			t.Fatalf("cpu=%q: expected %d, got %d", tc.raw, tc.expected, got)
		}
	}
}

func TestParseSandboxMemoryMB(t *testing.T) {
	cases := []struct {
		raw      string
		expected int32
		wantErr  bool
	}{
		{raw: "512Mi", expected: 512},
		{raw: "4Gi", expected: 4096},
		{raw: "512M", expected: 512},
		{raw: "4G", expected: 4096},
		{raw: "4096", expected: 4096},
		{raw: "0", wantErr: true},
	}

	for _, tc := range cases {
		got, err := ParseSandboxMemoryMB(tc.raw)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("memory=%q: expected error, got nil", tc.raw)
			}
			continue
		}
		if err != nil {
			t.Fatalf("memory=%q: unexpected error: %v", tc.raw, err)
		}
		if got != tc.expected {
			t.Fatalf("memory=%q: expected %d, got %d", tc.raw, tc.expected, got)
		}
	}
}

func TestResolveSandboxResourceSpec_UsesOverridesAndDefaults(t *testing.T) {
	base := testBaseTemplateInfo()
	env := &backend.Env{
		Name:    "demo",
		Version: "1.0.0",
		DeployConfig: map[string]interface{}{
			"cpu":    "2C",
			"memory": "4Gi",
		},
	}
	MarkInstanceResourceOverrides(env.DeployConfig, true, true)

	spec, needsDerived, err := resolveSandboxResourceSpec(env, base)
	if err != nil {
		t.Fatalf("resolveSandboxResourceSpec: %v", err)
	}
	if !needsDerived {
		t.Fatalf("expected derived template to be required")
	}
	if spec.CPUCount != 2 || spec.MemoryMB != 4096 {
		t.Fatalf("expected cpu=2 memory=4096, got %#v", spec)
	}
}

func TestResolveSandboxResourceSpec_InvalidLegacyConfigFallsBackToBase(t *testing.T) {
	base := testBaseTemplateInfo()
	env := &backend.Env{
		Name:    "demo",
		Version: "1.0.0",
		DeployConfig: map[string]interface{}{
			"cpu":    "bad-value",
			"memory": "4Gi",
		},
	}

	spec, needsDerived, err := resolveSandboxResourceSpec(env, base)
	if err != nil {
		t.Fatalf("resolveSandboxResourceSpec: %v", err)
	}
	if !needsDerived {
		t.Fatalf("expected derived template to be required because memory differs from base")
	}
	if spec.CPUCount != base.CpuCount {
		t.Fatalf("expected invalid legacy cpu to fall back to base cpu=%d, got %d", base.CpuCount, spec.CPUCount)
	}
	if spec.MemoryMB != 4096 {
		t.Fatalf("expected memory override to parse to 4096Mi, got %d", spec.MemoryMB)
	}
}

func TestResolveTemplateForCreate_UsesBaseTemplateWhenResourcesMatchDefaults(t *testing.T) {
	svc := newTestSandboxService()
	base := testBaseTemplateInfo()
	fakeClient := newFakeSandboxTemplateClient(base)
	svc.templateClientFactory = func() (sandboxTemplateClient, error) {
		return fakeClient, nil
	}

	templateName, err := svc.resolveTemplateForCreate(&backend.Env{
		DeployConfig: map[string]interface{}{
			"sandbox_template": "base",
			"cpu":              "1",
			"memory":           "2Gi",
		},
	}, "base")
	if err != nil {
		t.Fatalf("resolveTemplateForCreate: %v", err)
	}
	if templateName != "base" {
		t.Fatalf("expected base template to be reused, got %q", templateName)
	}
	if fakeClient.createCalls != 0 {
		t.Fatalf("expected no derived template creation, got %d", fakeClient.createCalls)
	}
}

func TestResolveTemplateForCreate_CreatesDerivedTemplate(t *testing.T) {
	svc := newTestSandboxService()
	base := testBaseTemplateInfo()
	fakeClient := newFakeSandboxTemplateClient(base)
	svc.templateClientFactory = func() (sandboxTemplateClient, error) {
		return fakeClient, nil
	}

	env := &backend.Env{
		DeployConfig: map[string]interface{}{
			"sandbox_template": "base",
			"cpu":              "2C",
			"memory":           "4Gi",
		},
	}
	MarkInstanceResourceOverrides(env.DeployConfig, true, true)

	templateName, err := svc.resolveTemplateForCreate(env, "base")
	if err != nil {
		t.Fatalf("resolveTemplateForCreate: %v", err)
	}
	if templateName != "aenv-auto-base-v3-c2-m4096" {
		t.Fatalf("unexpected derived template name: %q", templateName)
	}
	if fakeClient.createCalls != 1 {
		t.Fatalf("expected one derived template creation, got %d", fakeClient.createCalls)
	}

	derived, err := fakeClient.GetTemplate(templateName)
	if err != nil {
		t.Fatalf("GetTemplate(%q): %v", templateName, err)
	}
	if derived.WarmUpReplica != 0 {
		t.Fatalf("expected derived template warmUpReplica=0, got %d", derived.WarmUpReplica)
	}
	if derived.TtlSeconds != base.TtlSeconds {
		t.Fatalf("expected derived template ttlSeconds=%d, got %d", base.TtlSeconds, derived.TtlSeconds)
	}
}

func TestResolveTemplateForCreate_RejectsOverridesForCustomTemplate(t *testing.T) {
	svc := newTestSandboxService()
	env := &backend.Env{
		DeployConfig: map[string]interface{}{
			"sandbox_template": "custom-template",
			"cpu":              "2C",
		},
	}
	MarkInstanceResourceOverrides(env.DeployConfig, true, false)

	if _, err := svc.resolveTemplateForCreate(env, "custom-template"); err == nil {
		t.Fatalf("expected custom template override to be rejected")
	}
}

func TestResolveTemplateForCreate_RejectsExistingDerivedTemplateWithWarmPool(t *testing.T) {
	svc := newTestSandboxService()
	base := testBaseTemplateInfo()
	derivedName := "aenv-auto-base-v3-c2-m4096"
	fakeClient := newFakeSandboxTemplateClient(base)
	fakeClient.templates[derivedName] = &sandboxtemplate.TemplateInfo{
		TemplateName:    derivedName,
		Version:         "v0",
		VersionNum:      0,
		RefImage:        base.RefImage,
		CpuCount:        2,
		MemoryMb:        4096,
		Port:            base.Port,
		HealthCheckPort: base.HealthCheckPort,
		WarmUpReplica:   1,
		TtlSeconds:      base.TtlSeconds,
	}
	svc.templateClientFactory = func() (sandboxTemplateClient, error) {
		return fakeClient, nil
	}

	env := &backend.Env{
		DeployConfig: map[string]interface{}{
			"sandbox_template": "base",
			"cpu":              "2C",
			"memory":           "4Gi",
		},
	}
	MarkInstanceResourceOverrides(env.DeployConfig, true, true)

	if _, err := svc.resolveTemplateForCreate(env, "base"); err == nil {
		t.Fatalf("expected existing derived template with warm pool to be rejected")
	}
}

func TestResolveTemplateForCreate_CreatesDerivedTemplateOnceUnderConcurrency(t *testing.T) {
	svc := newTestSandboxService()
	base := testBaseTemplateInfo()
	fakeClient := newFakeSandboxTemplateClient(base)
	svc.templateClientFactory = func() (sandboxTemplateClient, error) {
		return fakeClient, nil
	}

	env := &backend.Env{
		DeployConfig: map[string]interface{}{
			"sandbox_template": "base",
			"cpu":              "2C",
			"memory":           "4Gi",
		},
	}
	MarkInstanceResourceOverrides(env.DeployConfig, true, true)

	var wg sync.WaitGroup
	errCh := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			templateName, err := svc.resolveTemplateForCreate(env, "base")
			if err != nil {
				errCh <- err
				return
			}
			if templateName != "aenv-auto-base-v3-c2-m4096" {
				errCh <- fmt.Errorf("unexpected template name %q", templateName)
			}
		}()
	}
	wg.Wait()
	close(errCh)

	for err := range errCh {
		if err != nil {
			t.Fatalf("resolveTemplateForCreate concurrency failure: %v", err)
		}
	}
	if fakeClient.createCalls != 1 {
		t.Fatalf("expected exactly one derived template creation, got %d", fakeClient.createCalls)
	}
}
