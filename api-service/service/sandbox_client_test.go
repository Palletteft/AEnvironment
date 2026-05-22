package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	backend "envhub/models"

	sandbox "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go"
	sandboxtemplate "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go/template"
)

func newTestSandboxService() *SandboxEnvInstanceService {
	return NewSandboxEnvInstanceService("fake-key", "https://fake.api", NewMemorySandboxStore())
}

type fakeSandboxTemplateLifecycleManager struct {
	templates     map[string]*sandboxtemplate.TemplateInfo
	getCalls      []string
	activeCalls   []string
	inactiveCalls []string
	getErr        error
	activeErr     error
	inactiveErr   error
}

func (f *fakeSandboxTemplateLifecycleManager) GetTemplate(name string) (*sandboxtemplate.TemplateInfo, error) {
	f.getCalls = append(f.getCalls, name)
	if f.getErr != nil {
		return nil, f.getErr
	}
	info, ok := f.templates[name]
	if !ok {
		return nil, fmt.Errorf("template %q not found", name)
	}
	cloned := *info
	return &cloned, nil
}

func (f *fakeSandboxTemplateLifecycleManager) EnsureTemplateActive(_ context.Context, name string) (*sandboxtemplate.TemplateInfo, error) {
	f.activeCalls = append(f.activeCalls, name)
	if f.activeErr != nil {
		return nil, f.activeErr
	}
	info, ok := f.templates[name]
	if !ok {
		return nil, fmt.Errorf("template %q not found", name)
	}
	cloned := *info
	return &cloned, nil
}

func (f *fakeSandboxTemplateLifecycleManager) EnsureTemplateInactiveNoWait(name string) (*sandboxtemplate.TemplateInfo, error) {
	f.inactiveCalls = append(f.inactiveCalls, name)
	if f.inactiveErr != nil {
		return nil, f.inactiveErr
	}
	info, ok := f.templates[name]
	if !ok {
		return nil, fmt.Errorf("template %q not found", name)
	}
	cloned := *info
	cloned.Status = sandboxtemplate.TemplateStatusDeactivated
	return &cloned, nil
}

// --- resolveTemplate ---

func TestResolveTemplate_FromDeployConfig(t *testing.T) {
	svc := newTestSandboxService()
	env := &backend.Env{
		DeployConfig: map[string]interface{}{"sandbox_template": "custom-tpl"},
	}
	if got := svc.resolveTemplate(env); got != "custom-tpl" {
		t.Errorf("expected 'custom-tpl', got %q", got)
	}
}

func TestResolveTemplate_Default(t *testing.T) {
	svc := newTestSandboxService()
	env := &backend.Env{}
	if got := svc.resolveTemplate(env); got != "base" {
		t.Errorf("expected 'base', got %q", got)
	}
}

func TestResolveTemplate_IgnoresBuildConfig(t *testing.T) {
	svc := newTestSandboxService()
	env := &backend.Env{
		DeployConfig: map[string]interface{}{},
		BuildConfig:  map[string]interface{}{"sandbox_template": "build-tpl"},
	}
	if got := svc.resolveTemplate(env); got != "base" {
		t.Errorf("expected 'base' (BuildConfig should be ignored), got %q", got)
	}
}

func TestResolveTemplateForCreate_ActivatesExplicitTemplate(t *testing.T) {
	svc := newTestSandboxService()
	manager := &fakeSandboxTemplateLifecycleManager{
		templates: map[string]*sandboxtemplate.TemplateInfo{
			"custom-tpl": {
				TemplateName: "custom-tpl",
				RefImage:     "harbor.example.com/demo:1.0.0",
			},
		},
	}
	svc.templateManager = manager
	env := &backend.Env{
		Name:    "demo",
		Version: "1.0.0",
		Artifacts: []backend.Artifact{
			{Type: "image", Content: "harbor.example.com/demo:1.0.0"},
		},
		DeployConfig: map[string]interface{}{"sandbox_template": "custom-tpl"},
	}

	resolved, err := svc.resolveTemplateForCreate(context.Background(), env)
	if err != nil {
		t.Fatalf("resolveTemplateForCreate returned error: %v", err)
	}
	if resolved.Name != "custom-tpl" || resolved.UsesAuto {
		t.Fatalf("expected explicit custom template, got %#v", resolved)
	}
	if len(manager.getCalls) != 0 {
		t.Fatalf("expected explicit template activation without auto template inspection, got get=%v", manager.getCalls)
	}
	if len(manager.activeCalls) != 1 || manager.activeCalls[0] != "custom-tpl" {
		t.Fatalf("expected activation with warm-ready wait for explicit template, got %v", manager.activeCalls)
	}
}

func TestResolveTemplateForCreate_UsesAutoTemplateWhenAvailable(t *testing.T) {
	svc := newTestSandboxService()
	env := &backend.Env{
		Name:    "demo",
		Version: "1.0.0",
		Artifacts: []backend.Artifact{
			{Type: "image", Content: "harbor.example.com/demo:1.0.0"},
		},
		DeployConfig: map[string]interface{}{},
	}
	autoName := autoSandboxTemplateName(env.Name, env.Version)
	manager := &fakeSandboxTemplateLifecycleManager{
		templates: map[string]*sandboxtemplate.TemplateInfo{
			autoName: &sandboxtemplate.TemplateInfo{
				TemplateName: autoName,
				RefImage:     "harbor.example.com/demo:1.0.0",
			},
		},
	}
	svc.templateManager = manager

	resolved, err := svc.resolveTemplateForCreate(context.Background(), env)
	if err != nil {
		t.Fatalf("resolveTemplateForCreate returned error: %v", err)
	}
	if resolved.Name != autoName || !resolved.UsesAuto {
		t.Fatalf("expected auto template %q, got %#v", autoName, resolved)
	}
	if len(manager.activeCalls) != 1 || manager.activeCalls[0] != autoName {
		t.Fatalf("expected activation with warm-ready wait for auto template %q, got %v", autoName, manager.activeCalls)
	}
}

func TestAutoSandboxTemplateNameKeepsVersionSuffix(t *testing.T) {
	t.Parallel()

	got := autoSandboxTemplateName("MCP Hello_World", "1.0.0")
	if got != "mcp-hello-world-1.0.0" {
		t.Fatalf("expected version suffix to match env version, got %q", got)
	}
}

func TestResolveTemplateForCreate_ReusesPreviousAutoTemplateWhenImageMatches(t *testing.T) {
	svc := newTestSandboxService()
	env := &backend.Env{
		Name:     "demo",
		Version:  "1.1.0",
		Versions: []string{"1.1.0", "1.0.0"},
		Artifacts: []backend.Artifact{
			{Type: "image", Content: "harbor.example.com/demo:shared"},
		},
		DeployConfig: map[string]interface{}{},
	}
	previousName := autoSandboxTemplateName(env.Name, "1.0.0")
	manager := &fakeSandboxTemplateLifecycleManager{
		templates: map[string]*sandboxtemplate.TemplateInfo{
			previousName: {
				TemplateName: previousName,
				RefImage:     "harbor.example.com/demo:shared",
			},
		},
	}
	svc.templateManager = manager

	resolved, err := svc.resolveTemplateForCreate(context.Background(), env)
	if err != nil {
		t.Fatalf("resolveTemplateForCreate returned error: %v", err)
	}
	if resolved.Name != previousName || !resolved.UsesAuto {
		t.Fatalf("expected previous auto template %q, got %#v", previousName, resolved)
	}
	if len(manager.activeCalls) != 1 || manager.activeCalls[0] != previousName {
		t.Fatalf("expected activation for previous auto template %q, got %v", previousName, manager.activeCalls)
	}
}

func TestResolveTemplateForCreate_FallsBackWhenPreviousAutoTemplateImageDiffers(t *testing.T) {
	svc := newTestSandboxService()
	env := &backend.Env{
		Name:     "demo",
		Version:  "1.1.0",
		Versions: []string{"1.1.0", "1.0.0"},
		Artifacts: []backend.Artifact{
			{Type: "image", Content: "harbor.example.com/demo:new"},
		},
		DeployConfig: map[string]interface{}{},
	}
	previousName := autoSandboxTemplateName(env.Name, "1.0.0")
	manager := &fakeSandboxTemplateLifecycleManager{
		templates: map[string]*sandboxtemplate.TemplateInfo{
			previousName: {
				TemplateName: previousName,
				RefImage:     "harbor.example.com/demo:old",
			},
		},
	}
	svc.templateManager = manager

	resolved, err := svc.resolveTemplateForCreate(context.Background(), env)
	if err != nil {
		t.Fatalf("resolveTemplateForCreate returned error: %v", err)
	}
	if resolved.Name != "base" || resolved.UsesAuto {
		t.Fatalf("expected base fallback, got %#v", resolved)
	}
	if len(manager.activeCalls) != 0 {
		t.Fatalf("expected no activation calls, got %v", manager.activeCalls)
	}
}

func TestResolveTemplateForCreate_FallsBackToBaseWhenAutoTemplateMissing(t *testing.T) {
	svc := newTestSandboxService()
	manager := &fakeSandboxTemplateLifecycleManager{
		templates: map[string]*sandboxtemplate.TemplateInfo{},
	}
	svc.templateManager = manager
	env := &backend.Env{
		Name:    "demo",
		Version: "1.0.0",
		Artifacts: []backend.Artifact{
			{Type: "image", Content: "harbor.example.com/demo:1.0.0"},
		},
		DeployConfig: map[string]interface{}{},
	}

	resolved, err := svc.resolveTemplateForCreate(context.Background(), env)
	if err != nil {
		t.Fatalf("resolveTemplateForCreate returned error: %v", err)
	}
	if resolved.Name != "base" || resolved.UsesAuto {
		t.Fatalf("expected base fallback, got %#v", resolved)
	}
	if len(manager.activeCalls) != 0 {
		t.Fatalf("expected no activation calls, got %v", manager.activeCalls)
	}
}

func TestResolveTemplateForCreate_FallsBackToBaseOnImageMismatch(t *testing.T) {
	svc := newTestSandboxService()
	env := &backend.Env{
		Name:    "demo",
		Version: "1.0.0",
		Artifacts: []backend.Artifact{
			{Type: "image", Content: "harbor.example.com/demo:1.0.0"},
		},
		DeployConfig: map[string]interface{}{},
	}
	autoName := autoSandboxTemplateName(env.Name, env.Version)
	manager := &fakeSandboxTemplateLifecycleManager{
		templates: map[string]*sandboxtemplate.TemplateInfo{
			autoName: &sandboxtemplate.TemplateInfo{
				TemplateName: autoName,
				RefImage:     "harbor.example.com/demo:old",
			},
		},
	}
	svc.templateManager = manager

	resolved, err := svc.resolveTemplateForCreate(context.Background(), env)
	if err != nil {
		t.Fatalf("resolveTemplateForCreate returned error: %v", err)
	}
	if resolved.Name != "base" || resolved.UsesAuto {
		t.Fatalf("expected base fallback, got %#v", resolved)
	}
	if len(manager.activeCalls) != 0 {
		t.Fatalf("expected no activation calls, got %v", manager.activeCalls)
	}
}

// --- resolveTimeout ---

func TestResolveTimeout_FromTTL(t *testing.T) {
	svc := newTestSandboxService()
	cases := []struct {
		ttl      string
		expected int
	}{
		{"60m", 3600},
		{"1h", 3600},
		{"30s", 30},
		{"2h30m", 9000},
	}
	for _, c := range cases {
		env := &backend.Env{DeployConfig: map[string]interface{}{"ttl": c.ttl}}
		if got := svc.resolveTimeout(env); got != c.expected {
			t.Errorf("ttl=%q: expected %d, got %d", c.ttl, c.expected, got)
		}
	}
}

func TestResolveTimeout_Default(t *testing.T) {
	svc := newTestSandboxService()
	env := &backend.Env{}
	if got := svc.resolveTimeout(env); got != 300 {
		t.Errorf("expected 300, got %d", got)
	}
}

func TestResolveTimeout_InvalidTTL(t *testing.T) {
	svc := newTestSandboxService()
	env := &backend.Env{DeployConfig: map[string]interface{}{"ttl": "bad"}}
	if got := svc.resolveTimeout(env); got != 300 {
		t.Errorf("expected 300 for invalid ttl, got %d", got)
	}
}

func TestResolveTTLString_FromDeployConfig(t *testing.T) {
	svc := newTestSandboxService()
	env := &backend.Env{DeployConfig: map[string]interface{}{"ttl": "60m"}}
	if got := svc.resolveTTLString(env); got != "60m" {
		t.Errorf("expected 60m, got %q", got)
	}
}

func TestResolveTTLString_DefaultEmpty(t *testing.T) {
	svc := newTestSandboxService()
	if got := svc.resolveTTLString(&backend.Env{}); got != "" {
		t.Errorf("expected empty ttl, got %q", got)
	}
}

// --- resolveEnvVars ---

func TestResolveEnvVars_MapStringString(t *testing.T) {
	svc := newTestSandboxService()
	env := &backend.Env{
		DeployConfig: map[string]interface{}{
			"environment_variables": map[string]string{"FOO": "bar"},
		},
	}
	got := svc.resolveEnvVars(env)
	if got["FOO"] != "bar" {
		t.Errorf("expected FOO=bar, got %v", got)
	}
}

func TestResolveEnvVars_MapStringInterface(t *testing.T) {
	svc := newTestSandboxService()
	env := &backend.Env{
		DeployConfig: map[string]interface{}{
			"environment_variables": map[string]interface{}{"KEY": "val", "NUM": 123},
		},
	}
	got := svc.resolveEnvVars(env)
	if got["KEY"] != "val" {
		t.Errorf("expected KEY=val, got %v", got)
	}
	if _, exists := got["NUM"]; exists {
		t.Errorf("non-string value NUM should be skipped, got %v", got)
	}
}

func TestResolveEnvVars_Nil(t *testing.T) {
	svc := newTestSandboxService()
	env := &backend.Env{}
	if got := svc.resolveEnvVars(env); got != nil {
		t.Errorf("expected nil, got %v", got)
	}
}

// --- resolveServicePort ---

func TestResolveServicePort_FromDeployConfig(t *testing.T) {
	svc := newTestSandboxService()
	env := &backend.Env{
		DeployConfig: map[string]interface{}{
			"service": map[string]interface{}{"port": 9001},
		},
	}
	if got := svc.resolveServicePort(env); got != 9001 {
		t.Errorf("expected 9001, got %d", got)
	}
}

func TestResolveServicePort_Default(t *testing.T) {
	svc := newTestSandboxService()
	env := &backend.Env{}
	if got := svc.resolveServicePort(env); got != DefaultSandboxServicePort {
		t.Errorf("expected %d, got %d", DefaultSandboxServicePort, got)
	}
}

// --- resolveMcpConfig ---

func TestResolveMcpConfig_StdioServer(t *testing.T) {
	svc := newTestSandboxService()
	env := &backend.Env{
		DeployConfig: map[string]interface{}{
			"mcp_servers": []interface{}{
				map[string]interface{}{
					"name":        "my-server",
					"description": "test server",
					"type":        "stdio",
					"stdio": map[string]interface{}{
						"command": "python3 server.py",
					},
				},
			},
		},
	}
	configs := svc.resolveMcpConfig(env)
	if len(configs) != 1 {
		t.Fatalf("expected 1 config, got %d", len(configs))
	}
	c := configs[0]
	if c.Name != "my-server" {
		t.Errorf("expected name 'my-server', got %q", c.Name)
	}
	if c.Type != sandbox.McpServerTypeStdio {
		t.Errorf("expected type stdio, got %q", c.Type)
	}
	if c.Stdio == nil || c.Stdio.Command != "python3 server.py" {
		t.Errorf("expected stdio command 'python3 server.py', got %v", c.Stdio)
	}
}

func TestResolveMcpConfig_SkipNoName(t *testing.T) {
	svc := newTestSandboxService()
	env := &backend.Env{
		DeployConfig: map[string]interface{}{
			"mcp_servers": []interface{}{
				map[string]interface{}{"type": "stdio"},
			},
		},
	}
	if configs := svc.resolveMcpConfig(env); len(configs) != 0 {
		t.Errorf("expected 0 configs for entry without name, got %d", len(configs))
	}
}

func TestResolveMcpConfig_Nil(t *testing.T) {
	svc := newTestSandboxService()
	env := &backend.Env{}
	if configs := svc.resolveMcpConfig(env); configs != nil {
		t.Errorf("expected nil, got %v", configs)
	}
}

// --- metadata / image building ---

func TestBuildMetadata_WithImage(t *testing.T) {
	env := &backend.Env{
		Artifacts: []backend.Artifact{
			{Type: "image", Content: "harbor.example.com/app:1.0"},
		},
	}
	image := env.GetImage()
	if image != "harbor.example.com/app:1.0" {
		t.Errorf("expected image from artifacts, got %q", image)
	}
}

func TestBuildMetadata_NoArtifacts(t *testing.T) {
	env := &backend.Env{}
	image := env.GetImage()
	if image != "" {
		t.Errorf("expected empty image, got %q", image)
	}
}

func TestBuildMetadata_WrongArtifactType(t *testing.T) {
	env := &backend.Env{
		Artifacts: []backend.Artifact{
			{Type: "binary", Content: "some-binary-url"},
		},
	}
	image := env.GetImage()
	if image != "" {
		t.Errorf("expected empty image for non-image artifact, got %q", image)
	}
}

func TestBuildMetadata_MultipleArtifacts(t *testing.T) {
	env := &backend.Env{
		Artifacts: []backend.Artifact{
			{Type: "binary", Content: "bin-url"},
			{Type: "image", Content: "harbor.example.com/app:2.0"},
			{Type: "docs", Content: "doc-url"},
		},
	}
	image := env.GetImage()
	if image != "harbor.example.com/app:2.0" {
		t.Errorf("expected 'harbor.example.com/app:2.0', got %q", image)
	}
}

// --- owner resolution ---

func TestOwnerResolution_FromDeployConfig(t *testing.T) {
	env := &backend.Env{
		Owner:        "struct-owner",
		DeployConfig: map[string]interface{}{"owner": "deploy-owner"},
	}
	// Simulate the logic in CreateEnvInstance
	meta := map[string]string{}
	owner := ""
	if env.Owner != "" {
		meta["owner"] = env.Owner
		owner = env.Owner
	}
	if o, ok := env.DeployConfig["owner"].(string); ok && o != "" {
		meta["owner"] = o
		owner = o
	}
	if owner != "deploy-owner" {
		t.Errorf("expected 'deploy-owner', got %q", owner)
	}
	if meta["owner"] != "deploy-owner" {
		t.Errorf("expected meta owner 'deploy-owner', got %q", meta["owner"])
	}
}

func TestOwnerResolution_FromStructOnly(t *testing.T) {
	env := &backend.Env{
		Owner:        "struct-owner",
		DeployConfig: map[string]interface{}{},
	}
	meta := map[string]string{}
	owner := ""
	if env.Owner != "" {
		meta["owner"] = env.Owner
		owner = env.Owner
	}
	if o, ok := env.DeployConfig["owner"].(string); ok && o != "" {
		meta["owner"] = o
		owner = o
	}
	if owner != "struct-owner" {
		t.Errorf("expected 'struct-owner', got %q", owner)
	}
}

// --- full parameter building (integration-style, no network) ---

func TestCreateOptionsBuilding(t *testing.T) {
	svc := newTestSandboxService()
	env := &backend.Env{
		Name:    "sandbox-demo",
		Version: "1.1.0",
		Owner:   "tester",
		Artifacts: []backend.Artifact{
			{Type: "image", Content: "harbor.example.com/sandbox-demo:1.1.0"},
		},
		DeployConfig: map[string]interface{}{
			"sandbox_template":      "base",
			"ttl":                   "60m",
			"environment_variables": map[string]interface{}{"envNAME": "sandbox-demo", "envversion": "1.1.0"},
			"owner":                 "api-caller",
		},
	}

	template := svc.resolveTemplate(env)
	timeout := svc.resolveTimeout(env)
	envVars := svc.resolveEnvVars(env)
	mcpServers := svc.resolveMcpConfig(env)

	if template != "base" {
		t.Errorf("template: expected 'base', got %q", template)
	}
	if timeout != 3600 {
		t.Errorf("timeout: expected 3600, got %d", timeout)
	}
	if envVars["envNAME"] != "sandbox-demo" {
		t.Errorf("envVars: expected envNAME=sandbox-demo, got %v", envVars)
	}
	if len(mcpServers) != 0 {
		t.Errorf("mcpServers: expected 0, got %d", len(mcpServers))
	}

	// Verify image in metadata
	image := env.GetImage()
	if image != "harbor.example.com/sandbox-demo:1.1.0" {
		t.Errorf("image: expected harbor url, got %q", image)
	}
}

func TestGetEnvInstance_UsesStoredTTL(t *testing.T) {
	store := NewMemorySandboxStore()
	if err := store.Save(context.Background(), "sb-1", &SandboxInstanceInfo{
		EnvName:    "sandbox-demo",
		EnvVersion: "1.0.0",
		Owner:      "tester",
		TTL:        "60m",
		McpURL:     "https://sandbox.example.com/mcp",
	}, time.Hour); err != nil {
		t.Fatalf("store save failed: %v", err)
	}

	svc := newTestSandboxService()
	svc.Store = store
	svc.getSandboxInfo = func(_ string, _ sandbox.ConnectionConfig) (*sandbox.SandboxInfo, error) {
		return &sandbox.SandboxInfo{
			SandboxID:     "sb-1",
			SandboxDomain: "sandbox.example.com",
			StartedAt:     time.Date(2026, time.April, 20, 8, 0, 0, 0, time.UTC),
			EndAt:         time.Date(2026, time.April, 20, 9, 0, 0, 0, time.UTC),
			State:         sandbox.SandboxStateRunning,
		}, nil
	}

	instance, err := svc.GetEnvInstance("sb-1")
	if err != nil {
		t.Fatalf("GetEnvInstance failed: %v", err)
	}
	if instance.TTL != "60m" {
		t.Fatalf("expected TTL 60m, got %q", instance.TTL)
	}
	if instance.McpURL != "https://sandbox.example.com/mcp" {
		t.Fatalf("expected MCP URL from store, got %q", instance.McpURL)
	}
}

func TestGetEnvInstance_FallsBackToSandboxLifetimeWhenStoredTTLIsMissing(t *testing.T) {
	store := NewMemorySandboxStore()
	if err := store.Save(context.Background(), "sb-1", &SandboxInstanceInfo{
		EnvName:    "sandbox-demo",
		EnvVersion: "1.0.0",
		Owner:      "tester",
	}, time.Hour); err != nil {
		t.Fatalf("store save failed: %v", err)
	}

	svc := newTestSandboxService()
	svc.Store = store
	svc.getSandboxInfo = func(_ string, _ sandbox.ConnectionConfig) (*sandbox.SandboxInfo, error) {
		return &sandbox.SandboxInfo{
			SandboxID:     "sb-1",
			SandboxDomain: "sandbox.example.com",
			StartedAt:     time.Date(2026, time.April, 20, 8, 0, 0, 0, time.UTC),
			EndAt:         time.Date(2026, time.April, 20, 9, 0, 0, 0, time.UTC),
			State:         sandbox.SandboxStateRunning,
		}, nil
	}

	instance, err := svc.GetEnvInstance("sb-1")
	if err != nil {
		t.Fatalf("GetEnvInstance failed: %v", err)
	}
	if instance.TTL != "1h0m0s" {
		t.Fatalf("expected derived TTL 1h0m0s, got %q", instance.TTL)
	}
}

func TestListEnvInstances_UsesStoredTTL(t *testing.T) {
	store := NewMemorySandboxStore()
	if err := store.Save(context.Background(), "sb-1", &SandboxInstanceInfo{
		EnvName:    "sandbox-demo",
		EnvVersion: "1.0.0",
		Owner:      "tester",
		TTL:        "60m",
		CreatedAt:  time.Date(2026, time.April, 20, 8, 0, 0, 0, time.UTC),
	}, time.Hour); err != nil {
		t.Fatalf("store save failed: %v", err)
	}

	svc := newTestSandboxService()
	svc.Store = store

	instances, err := svc.ListEnvInstances("sandbox-demo")
	if err != nil {
		t.Fatalf("ListEnvInstances failed: %v", err)
	}
	if len(instances) != 1 {
		t.Fatalf("expected 1 instance, got %d", len(instances))
	}
	if instances[0].TTL != "60m" {
		t.Fatalf("expected TTL 60m, got %q", instances[0].TTL)
	}
}

func TestDeactivateTemplateAfterDelete_DeactivatesLastCustomTemplateInstance(t *testing.T) {
	store := NewMemorySandboxStore()
	manager := &fakeSandboxTemplateLifecycleManager{
		templates: map[string]*sandboxtemplate.TemplateInfo{
			"custom-tpl": {TemplateName: "custom-tpl"},
		},
	}
	svc := newTestSandboxService()
	svc.Store = store
	svc.templateManager = manager

	deleted := &SandboxInstanceInfo{Template: "custom-tpl"}
	svc.deactivateTemplateAfterDelete(context.Background(), "sb-1", deleted)

	if len(manager.inactiveCalls) != 1 || manager.inactiveCalls[0] != "custom-tpl" {
		t.Fatalf("expected custom template to be deactivated after last instance delete, got %v", manager.inactiveCalls)
	}
}

func TestDeactivateTemplateAfterDelete_SkipsDefaultTemplates(t *testing.T) {
	defaultTemplates := []string{"", "base", "claude-code", "code-interpreter", "codex", "cursor", "mcp-gateway"}
	for _, template := range defaultTemplates {
		t.Run(template, func(t *testing.T) {
			manager := &fakeSandboxTemplateLifecycleManager{templates: map[string]*sandboxtemplate.TemplateInfo{}}
			svc := newTestSandboxService()
			svc.templateManager = manager

			svc.deactivateTemplateAfterDelete(context.Background(), "sb-1", &SandboxInstanceInfo{Template: template})

			if len(manager.inactiveCalls) != 0 {
				t.Fatalf("expected default template %q not to be deactivated, got %v", template, manager.inactiveCalls)
			}
		})
	}
}

func TestDeactivateTemplateAfterDelete_SkipsWhenTemplateStillInUse(t *testing.T) {
	store := NewMemorySandboxStore()
	if err := store.Save(context.Background(), "sb-2", &SandboxInstanceInfo{
		EnvName:  "demo",
		Template: "custom-tpl",
	}, time.Hour); err != nil {
		t.Fatalf("store save failed: %v", err)
	}
	manager := &fakeSandboxTemplateLifecycleManager{
		templates: map[string]*sandboxtemplate.TemplateInfo{
			"custom-tpl": {TemplateName: "custom-tpl"},
		},
	}
	svc := newTestSandboxService()
	svc.Store = store
	svc.templateManager = manager

	svc.deactivateTemplateAfterDelete(context.Background(), "sb-1", &SandboxInstanceInfo{Template: "custom-tpl"})

	if len(manager.inactiveCalls) != 0 {
		t.Fatalf("expected shared custom template not to be deactivated, got %v", manager.inactiveCalls)
	}
}
