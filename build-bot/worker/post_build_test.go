package worker

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

type fakeImageSigner struct {
	images []string
	err    error
}

func (f *fakeImageSigner) SignImage(_ context.Context, _ *Task, image string) error {
	f.images = append(f.images, image)
	return f.err
}

type fakeAutoSandboxTemplateManager struct {
	specs []AutoSandboxTemplateSpec
	err   error
}

func (f *fakeAutoSandboxTemplateManager) EnsureAutoSandboxTemplate(_ context.Context, _ *Task, spec AutoSandboxTemplateSpec) error {
	f.specs = append(f.specs, spec)
	return f.err
}

func TestAutoSandboxTemplateNameSanitizesNameAndVersion(t *testing.T) {
	t.Parallel()

	got := AutoSandboxTemplateName("MCP Hello_World", "1.0.0")
	if got != "mcp-hello-world-1.0.0" {
		t.Fatalf("expected sanitized template name, got %q", got)
	}

	long := AutoSandboxTemplateName("very-long-env-name-with-many-many-many-segments-for-template-name", "1.0.0")
	if len(long) > 63 {
		t.Fatalf("expected template name <= 63 chars, got %d: %q", len(long), long)
	}
}

func TestPreviousAutoSandboxTemplateNameUsesPreviousVersion(t *testing.T) {
	t.Parallel()

	got := PreviousAutoSandboxTemplateName("demo", "1.1.0", []string{"1.2.0", "1.1.0", "1.0.0"})
	if got != "demo-1.0.0" {
		t.Fatalf("expected previous template name, got %q", got)
	}
}

func TestSignBuiltImageFetchesEnvDetailAndSignsImage(t *testing.T) {
	t.Parallel()

	signer := &fakeImageSigner{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/env-detail" {
			t.Fatalf("expected /env-detail, got %s", r.URL.Path)
		}
		if r.URL.Query().Get("name") != "demo" || r.URL.Query().Get("version") != "1.0.0" {
			t.Fatalf("unexpected query: %s", r.URL.RawQuery)
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"success": true,
			"code":    0,
			"data": map[string]interface{}{
				"name":    "demo",
				"version": "1.0.0",
				"artifacts": []map[string]interface{}{
					{"type": "image", "content": "harbor.example.com/demo:1.0.0"},
				},
				"deploy_config": map[string]interface{}{
					"cpu":    "2C",
					"memory": "4Gi",
				},
			},
		})
	}))
	defer server.Close()

	pool := NewPool(1, t.TempDir(), t.TempDir(), server.URL, "", 0, WithImageSigner(signer))
	task := &Task{EnvName: "demo", Version: "1.0.0"}
	env, image, err := pool.signBuiltImage(context.Background(), task, t.TempDir())
	if err != nil {
		t.Fatalf("signBuiltImage returned error: %v", err)
	}
	if image != "harbor.example.com/demo:1.0.0" || env.GetImage() != image {
		t.Fatalf("unexpected image: env=%q image=%q", env.GetImage(), image)
	}
	if len(signer.images) != 1 || signer.images[0] != image {
		t.Fatalf("expected signer to receive %q, got %v", image, signer.images)
	}
}

func TestSignBuiltImageUsesLocalConfigWhenEnvHubMissing(t *testing.T) {
	t.Parallel()

	signer := &fakeImageSigner{}
	workDir := t.TempDir()
	writeConfig(t, workDir, map[string]interface{}{
		"name":    "local-demo",
		"version": "1.0.0",
		"artifacts": []map[string]interface{}{
			{"type": "image", "content": "harbor.example.com/local-demo:1.0.0"},
		},
		"deployConfig": map[string]interface{}{
			"cpu":    "1",
			"memory": "1Gi",
		},
	})

	pool := NewPool(1, t.TempDir(), t.TempDir(), "http://127.0.0.1:1", "", 0, WithImageSigner(signer))
	task := &Task{EnvName: "local-demo", Version: "1.0.0"}
	env, image, err := pool.signBuiltImage(context.Background(), task, workDir)
	if err != nil {
		t.Fatalf("signBuiltImage returned error: %v", err)
	}
	if image != "harbor.example.com/local-demo:1.0.0" || env.GetImage() != image {
		t.Fatalf("unexpected image: env=%q image=%q", env.GetImage(), image)
	}
	if len(signer.images) != 1 || signer.images[0] != image {
		t.Fatalf("expected signer to receive %q, got %v", image, signer.images)
	}
}

func TestEnsureAutoSandboxTemplateMarksUserTemplateReusable(t *testing.T) {
	t.Parallel()

	manager := &fakeAutoSandboxTemplateManager{}
	pool := NewPool(1, t.TempDir(), t.TempDir(), "", "", 0, WithAutoSandboxTemplateManager(manager))
	task := &Task{}
	env := &buildEnvDetail{
		Name:         "demo",
		Version:      "1.0.0",
		DeployConfig: map[string]interface{}{"sandbox_template": "custom-tpl", "cpu": "2C", "memory": "4Gi"},
	}

	if err := pool.ensureAutoSandboxTemplate(context.Background(), task, env, "harbor.example.com/demo:1.0.0"); err != nil {
		t.Fatalf("ensureAutoSandboxTemplate returned error: %v", err)
	}
	if len(manager.specs) != 1 {
		t.Fatalf("expected 1 template call, got %d", len(manager.specs))
	}
	spec := manager.specs[0]
	if spec.Name != "custom-tpl" || spec.RefImage != "harbor.example.com/demo:1.0.0" || spec.CPU != "2C" || spec.Memory != "4Gi" {
		t.Fatalf("unexpected custom template spec: %#v", spec)
	}
	if spec.WarmUpReplica != defaultSandboxTemplateWarmUpReplica {
		t.Fatalf("expected default warm-up replica %d, got %d", defaultSandboxTemplateWarmUpReplica, spec.WarmUpReplica)
	}
	if !spec.ReuseExistingTemplate {
		t.Fatalf("expected user template spec to allow reusing an existing template")
	}
}

func TestEnsureAutoSandboxTemplateBuildsSpec(t *testing.T) {
	t.Parallel()

	manager := &fakeAutoSandboxTemplateManager{}
	pool := NewPool(1, t.TempDir(), t.TempDir(), "", "", 0, WithAutoSandboxTemplateManager(manager))
	task := &Task{}
	env := &buildEnvDetail{
		Name:         "demo",
		Version:      "1.0.0",
		Versions:     []string{"1.0.0", "0.9.0"},
		DeployConfig: map[string]interface{}{"cpu": "2C", "memory": "4Gi", "warm_pool_size": float64(3)},
	}

	image := "harbor.example.com/demo:1.0.0"
	if err := pool.ensureAutoSandboxTemplate(context.Background(), task, env, image); err != nil {
		t.Fatalf("ensureAutoSandboxTemplate returned error: %v", err)
	}
	if len(manager.specs) != 1 {
		t.Fatalf("expected 1 auto template call, got %d", len(manager.specs))
	}
	spec := manager.specs[0]
	if spec.Name != "demo-1.0.0" || spec.RefImage != image || spec.CPU != "2C" || spec.Memory != "4Gi" {
		t.Fatalf("unexpected auto template spec: %#v", spec)
	}
	if spec.WarmUpReplica != 3 {
		t.Fatalf("expected warm-up replica 3, got %d", spec.WarmUpReplica)
	}
	if spec.PreviousTemplateName != "demo-0.9.0" {
		t.Fatalf("expected previous template name demo-0.9.0, got %q", spec.PreviousTemplateName)
	}
}

func TestEnsureAutoSandboxTemplateCreatesCustomTemplateWhenSandboxTemplateEmpty(t *testing.T) {
	t.Parallel()

	manager := &fakeAutoSandboxTemplateManager{}
	pool := NewPool(1, t.TempDir(), t.TempDir(), "", "", 0, WithAutoSandboxTemplateManager(manager))
	task := &Task{}
	env := &buildEnvDetail{
		Name:         "demo",
		Version:      "1.0.0",
		DeployConfig: map[string]interface{}{"sandbox_template": "", "cpu": "2C", "memory": "4Gi"},
	}

	image := "harbor.example.com/demo:1.0.0"
	if err := pool.ensureAutoSandboxTemplate(context.Background(), task, env, image); err != nil {
		t.Fatalf("ensureAutoSandboxTemplate returned error: %v", err)
	}
	if len(manager.specs) != 1 {
		t.Fatalf("expected 1 auto template call, got %d", len(manager.specs))
	}
	spec := manager.specs[0]
	if spec.Name != "demo-1.0.0" {
		t.Fatalf("expected template name from env name and version, got %q", spec.Name)
	}
	if spec.ReuseExistingTemplate {
		t.Fatalf("expected empty sandbox_template to create a custom template")
	}
}

func TestEnsureAutoSandboxTemplateRequiresCPUAndMemory(t *testing.T) {
	t.Parallel()

	pool := NewPool(1, t.TempDir(), t.TempDir(), "", "", 0, WithAutoSandboxTemplateManager(&fakeAutoSandboxTemplateManager{}))
	task := &Task{}
	env := &buildEnvDetail{
		Name:         "demo",
		Version:      "1.0.0",
		DeployConfig: map[string]interface{}{"cpu": "2C"},
	}

	if err := pool.ensureAutoSandboxTemplate(context.Background(), task, env, "harbor.example.com/demo:1.0.0"); err == nil {
		t.Fatalf("expected memory validation error")
	}
}

func TestEnsureAutoSandboxTemplateRejectsInvalidWarmPoolSize(t *testing.T) {
	t.Parallel()

	pool := NewPool(1, t.TempDir(), t.TempDir(), "", "", 0, WithAutoSandboxTemplateManager(&fakeAutoSandboxTemplateManager{}))
	task := &Task{}
	env := &buildEnvDetail{
		Name:         "demo",
		Version:      "1.0.0",
		DeployConfig: map[string]interface{}{"cpu": "2C", "memory": "4Gi", "warm_pool_size": float64(0)},
	}

	if err := pool.ensureAutoSandboxTemplate(context.Background(), task, env, "harbor.example.com/demo:1.0.0"); err == nil {
		t.Fatalf("expected warm_pool_size validation error")
	}
}

func writeConfig(t *testing.T, dir string, data map[string]interface{}) {
	t.Helper()
	body, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), body, 0644); err != nil {
		t.Fatal(err)
	}
}
