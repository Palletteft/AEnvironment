package worker

import (
	"context"
	"fmt"
	"testing"

	sandboxtemplate "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go/template"
)

type fakeSandboxTemplateClient struct {
	template      *sandboxtemplate.TemplateInfo
	templates     map[string]*sandboxtemplate.TemplateInfo
	created       []sandboxtemplate.CreateTemplateOpts
	statusChanges []sandboxtemplate.TemplateStatus
}

func (f *fakeSandboxTemplateClient) GetTemplate(name string) (*sandboxtemplate.TemplateInfo, error) {
	if f.templates != nil {
		if template := f.templates[name]; template != nil {
			return template, nil
		}
		return nil, fmt.Errorf("template %s not found", name)
	}
	if f.template == nil {
		return nil, fmt.Errorf("template %s not found", name)
	}
	return f.template, nil
}

func (f *fakeSandboxTemplateClient) CreateTemplate(opts sandboxtemplate.CreateTemplateOpts) (*sandboxtemplate.TemplateInfo, error) {
	f.created = append(f.created, opts)
	f.template = readyTemplate(opts.Name, opts.RefImage)
	if f.templates != nil {
		f.templates[opts.Name] = f.template
	}
	return f.template, nil
}

func (f *fakeSandboxTemplateClient) ChangeTemplateStatus(_ string, status sandboxtemplate.TemplateStatus) error {
	f.statusChanges = append(f.statusChanges, status)
	if f.template != nil {
		f.template.Status = status
	}
	return nil
}

func TestEnsureAutoSandboxTemplateReusesExistingUserTemplate(t *testing.T) {
	t.Parallel()

	client := &fakeSandboxTemplateClient{
		template: readyTemplate("custom-tpl", "harbor.example.com/old:1.0.0"),
	}
	manager := &SDKSandboxTemplateManager{
		clientFactory: func() (sandboxTemplateClient, error) {
			return client, nil
		},
	}
	spec := AutoSandboxTemplateSpec{
		Name:                  "custom-tpl",
		RefImage:              "harbor.example.com/new:1.0.0",
		CPU:                   "2",
		Memory:                "4Gi",
		WarmUpReplica:         2,
		ReuseExistingTemplate: true,
	}

	if err := manager.EnsureAutoSandboxTemplate(context.Background(), &Task{}, spec); err != nil {
		t.Fatalf("EnsureAutoSandboxTemplate returned error: %v", err)
	}
	if len(client.created) != 0 {
		t.Fatalf("expected existing user template to be reused, got creates: %#v", client.created)
	}
	if len(client.statusChanges) != 0 {
		t.Fatalf("expected existing user template status to remain unchanged, got: %#v", client.statusChanges)
	}
}

func TestEnsureAutoSandboxTemplateCreatesMissingUserTemplateWithWarmPoolAndDeactivation(t *testing.T) {
	t.Parallel()

	client := &fakeSandboxTemplateClient{}
	manager := &SDKSandboxTemplateManager{
		clientFactory: func() (sandboxTemplateClient, error) {
			return client, nil
		},
	}
	spec := AutoSandboxTemplateSpec{
		Name:                  "custom-tpl",
		RefImage:              "harbor.example.com/new:1.0.0",
		CPU:                   "2",
		Memory:                "4Gi",
		WarmUpReplica:         2,
		ReuseExistingTemplate: true,
	}

	if err := manager.EnsureAutoSandboxTemplate(context.Background(), &Task{}, spec); err != nil {
		t.Fatalf("EnsureAutoSandboxTemplate returned error: %v", err)
	}
	if len(client.created) != 1 {
		t.Fatalf("expected missing user template to be created, got %d creates", len(client.created))
	}
	if got := client.created[0].Name; got != "custom-tpl" {
		t.Fatalf("unexpected created template name: %q", got)
	}
	if got := client.created[0].RefImage; got != "harbor.example.com/new:1.0.0" {
		t.Fatalf("unexpected created template image: %q", got)
	}
	if got := client.created[0].WarmUpReplica; got != 2 {
		t.Fatalf("expected warm-up replica 2, got %d", got)
	}
	if len(client.statusChanges) != 1 || client.statusChanges[0] != sandboxtemplate.TemplateStatusDeactivated {
		t.Fatalf("expected created template to be deactivated after warm-up, got: %#v", client.statusChanges)
	}
}

func TestEnsureAutoSandboxTemplateCreatesAutoTemplateWithWarmPoolAndDeactivation(t *testing.T) {
	t.Parallel()

	client := &fakeSandboxTemplateClient{}
	manager := &SDKSandboxTemplateManager{
		clientFactory: func() (sandboxTemplateClient, error) {
			return client, nil
		},
	}
	spec := AutoSandboxTemplateSpec{
		Name:     "aenv-demo-1-0-0",
		RefImage: "harbor.example.com/demo:1.0.0",
		CPU:      "1",
		Memory:   "1Gi",
	}

	if err := manager.EnsureAutoSandboxTemplate(context.Background(), &Task{}, spec); err != nil {
		t.Fatalf("EnsureAutoSandboxTemplate returned error: %v", err)
	}
	if len(client.created) != 1 {
		t.Fatalf("expected auto template to be created, got %d creates", len(client.created))
	}
	created := client.created[0]
	if created.Name != spec.Name || created.RefImage != spec.RefImage {
		t.Fatalf("unexpected created template: %#v", created)
	}
	if created.WarmUpReplica != defaultSandboxTemplateWarmUpReplica {
		t.Fatalf("expected warm-up replica %d, got %d", defaultSandboxTemplateWarmUpReplica, created.WarmUpReplica)
	}
	if len(client.statusChanges) != 1 || client.statusChanges[0] != sandboxtemplate.TemplateStatusDeactivated {
		t.Fatalf("expected created template to be deactivated after warm-up, got: %#v", client.statusChanges)
	}
}

func TestEnsureAutoSandboxTemplateReusesPreviousAutoTemplateWhenImageMatches(t *testing.T) {
	t.Parallel()

	client := &fakeSandboxTemplateClient{
		templates: map[string]*sandboxtemplate.TemplateInfo{
			"demo-1.0.0": readyTemplate("demo-1.0.0", "harbor.example.com/demo:shared"),
		},
	}
	manager := &SDKSandboxTemplateManager{
		clientFactory: func() (sandboxTemplateClient, error) {
			return client, nil
		},
	}
	spec := AutoSandboxTemplateSpec{
		Name:                 "demo-1.1.0",
		PreviousTemplateName: "demo-1.0.0",
		RefImage:             "harbor.example.com/demo:shared",
		CPU:                  "1",
		Memory:               "1Gi",
	}

	if err := manager.EnsureAutoSandboxTemplate(context.Background(), &Task{}, spec); err != nil {
		t.Fatalf("EnsureAutoSandboxTemplate returned error: %v", err)
	}
	if len(client.created) != 0 {
		t.Fatalf("expected previous template to be reused without create, got creates: %#v", client.created)
	}
	if len(client.statusChanges) != 0 {
		t.Fatalf("expected previous template status to remain unchanged, got: %#v", client.statusChanges)
	}
}

func TestEnsureAutoSandboxTemplateCreatesCurrentTemplateWhenPreviousImageDiffers(t *testing.T) {
	t.Parallel()

	client := &fakeSandboxTemplateClient{
		templates: map[string]*sandboxtemplate.TemplateInfo{
			"demo-1.0.0": readyTemplate("demo-1.0.0", "harbor.example.com/demo:old"),
		},
	}
	manager := &SDKSandboxTemplateManager{
		clientFactory: func() (sandboxTemplateClient, error) {
			return client, nil
		},
	}
	spec := AutoSandboxTemplateSpec{
		Name:                 "demo-1.1.0",
		PreviousTemplateName: "demo-1.0.0",
		RefImage:             "harbor.example.com/demo:new",
		CPU:                  "1",
		Memory:               "1Gi",
	}

	if err := manager.EnsureAutoSandboxTemplate(context.Background(), &Task{}, spec); err != nil {
		t.Fatalf("EnsureAutoSandboxTemplate returned error: %v", err)
	}
	if len(client.created) != 1 {
		t.Fatalf("expected current template to be created, got %d creates", len(client.created))
	}
	if client.created[0].Name != "demo-1.1.0" || client.created[0].RefImage != "harbor.example.com/demo:new" {
		t.Fatalf("unexpected created template: %#v", client.created[0])
	}
}

func readyTemplate(name, image string) *sandboxtemplate.TemplateInfo {
	return &sandboxtemplate.TemplateInfo{
		TemplateName:  name,
		Status:        sandboxtemplate.TemplateStatusActive,
		RefImage:      image,
		WarmUpReplica: defaultSandboxTemplateWarmUpReplica,
		EcpStatus: &sandboxtemplate.TemplateEcpStatus{
			Ready:             true,
			WarmSizeAvailable: int(defaultSandboxTemplateWarmUpReplica),
		},
	}
}
