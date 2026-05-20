package worker

import (
	"context"
	"fmt"
	"testing"

	sandboxtemplate "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go/template"
)

type fakeSandboxTemplateClient struct {
	template      *sandboxtemplate.TemplateInfo
	created       []sandboxtemplate.CreateTemplateOpts
	statusChanges []sandboxtemplate.TemplateStatus
}

func (f *fakeSandboxTemplateClient) GetTemplate(name string) (*sandboxtemplate.TemplateInfo, error) {
	if f.template == nil {
		return nil, fmt.Errorf("template %s not found", name)
	}
	return f.template, nil
}

func (f *fakeSandboxTemplateClient) CreateTemplate(opts sandboxtemplate.CreateTemplateOpts) (*sandboxtemplate.TemplateInfo, error) {
	f.created = append(f.created, opts)
	f.template = readyTemplate(opts.Name, opts.RefImage)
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
		Port:                  8081,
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
		Port:                  8081,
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
	if got := client.created[0].WarmUpReplica; got != defaultSandboxTemplateWarmUpReplica {
		t.Fatalf("expected warm-up replica %d, got %d", defaultSandboxTemplateWarmUpReplica, got)
	}
	if got := client.created[0].Port; got != 8081 {
		t.Fatalf("expected port 8081, got %d", got)
	}
	if got := client.created[0].HealthCheckPort; got != 8081 {
		t.Fatalf("expected health check port 8081, got %d", got)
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
		Port:     9001,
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
	if created.Port != 9001 {
		t.Fatalf("expected port 9001, got %d", created.Port)
	}
	if created.HealthCheckPort != 9001 {
		t.Fatalf("expected health check port 9001, got %d", created.HealthCheckPort)
	}
	if len(client.statusChanges) != 1 || client.statusChanges[0] != sandboxtemplate.TemplateStatusDeactivated {
		t.Fatalf("expected created template to be deactivated after warm-up, got: %#v", client.statusChanges)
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
