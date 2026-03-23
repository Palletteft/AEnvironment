package service

import (
	"testing"

	backend "envhub/models"
)

func TestBuiltinCapabilitiesWhenDeployHasNoSandboxCapabilities(t *testing.T) {
	env := &backend.Env{
		DeployConfig: map[string]interface{}{
			"backend": "sandbox",
		},
	}
	capabilities := GetCapabilitiesFromDeployConfig(env.DeployConfig)
	if capabilities != nil {
		t.Fatalf("GetCapabilitiesFromDeployConfig: want nil when key absent, got %#v", capabilities)
	}
	template := getSandboxTemplate(env)
	if template != "" {
		t.Fatalf("getSandboxTemplate: want empty, got %q", template)
	}
	if template == "" {
		template = "base"
	}
	capabilities = GetCapabilitiesForTemplate(template)
	if len(capabilities) == 0 {
		t.Fatal("base template should yield non-empty capabilities")
	}
	tools := GenerateBuiltinTools(capabilities)
	if len(tools) == 0 {
		t.Fatal("base capabilities should generate builtin sandbox tools")
	}
}
