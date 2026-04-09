package service

import (
	"fmt"
	"strconv"
	"strings"
	"sync"

	log "api-service/logger"
	backend "envhub/models"
	sandbox "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go"
	sandboxtemplate "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go/template"
)

const (
	deployConfigCPUOverrideKey    = "__aenv_instance_cpu_override"
	deployConfigMemoryOverrideKey = "__aenv_instance_memory_override"
)

type sandboxTemplateClient interface {
	GetTemplate(name string) (*sandboxtemplate.TemplateInfo, error)
	CreateTemplate(opts sandboxtemplate.CreateTemplateOpts) (*sandboxtemplate.TemplateInfo, error)
}

type sandboxResourceSpec struct {
	CPUCount int32
	MemoryMB int32
}

func newSandboxTemplateClientFactory(config sandbox.ConnectionConfig) func() (sandboxTemplateClient, error) {
	return func() (sandboxTemplateClient, error) {
		return sandboxtemplate.New(config)
	}
}

func ParseSandboxCPUCount(raw string) (int32, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return 0, fmt.Errorf("cpu must not be empty")
	}

	if strings.HasSuffix(strings.ToLower(value), "c") {
		value = strings.TrimSpace(value[:len(value)-1])
	}

	count, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("cpu must be a positive integer like 2 or 2C")
	}
	if count <= 0 {
		return 0, fmt.Errorf("cpu must be positive")
	}

	return int32(count), nil
}

func ParseSandboxMemoryMB(raw string) (int32, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return 0, fmt.Errorf("memory must not be empty")
	}

	lower := strings.ToLower(value)
	multiplier := int64(1)
	switch {
	case strings.HasSuffix(lower, "gi"):
		value = strings.TrimSpace(value[:len(value)-2])
		multiplier = 1024
	case strings.HasSuffix(lower, "mi"):
		value = strings.TrimSpace(value[:len(value)-2])
	case strings.HasSuffix(lower, "g"):
		value = strings.TrimSpace(value[:len(value)-1])
		multiplier = 1024
	case strings.HasSuffix(lower, "m"):
		value = strings.TrimSpace(value[:len(value)-1])
	}

	amount, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("memory must be a positive integer like 512Mi or 4Gi")
	}
	if amount <= 0 {
		return 0, fmt.Errorf("memory must be positive")
	}

	total := int64(amount) * multiplier
	if total <= 0 || total > int64(^uint32(0)>>1) {
		return 0, fmt.Errorf("memory value is out of range")
	}
	return int32(total), nil
}

func MarkInstanceResourceOverrides(deployConfig map[string]interface{}, cpuOverride, memoryOverride bool) {
	if deployConfig == nil {
		return
	}
	if cpuOverride {
		deployConfig[deployConfigCPUOverrideKey] = true
	}
	if memoryOverride {
		deployConfig[deployConfigMemoryOverrideKey] = true
	}
}

func ClearInstanceResourceOverrideMarkers(deployConfig map[string]interface{}) {
	if deployConfig == nil {
		return
	}
	delete(deployConfig, deployConfigCPUOverrideKey)
	delete(deployConfig, deployConfigMemoryOverrideKey)
}

func hasInstanceCPUOverride(env *backend.Env) bool {
	if env == nil || env.DeployConfig == nil {
		return false
	}
	override, _ := env.DeployConfig[deployConfigCPUOverrideKey].(bool)
	return override
}

func hasInstanceMemoryOverride(env *backend.Env) bool {
	if env == nil || env.DeployConfig == nil {
		return false
	}
	override, _ := env.DeployConfig[deployConfigMemoryOverrideKey].(bool)
	return override
}

func hasAnyInstanceResourceOverride(env *backend.Env) bool {
	return hasInstanceCPUOverride(env) || hasInstanceMemoryOverride(env)
}

func resolveSandboxResourceSpec(env *backend.Env, baseInfo *sandboxtemplate.TemplateInfo) (sandboxResourceSpec, bool, error) {
	if baseInfo == nil {
		return sandboxResourceSpec{}, false, fmt.Errorf("base template info is required")
	}
	if baseInfo.CpuCount <= 0 {
		return sandboxResourceSpec{}, false, fmt.Errorf("base template %q returned invalid cpuCount=%d", baseInfo.TemplateName, baseInfo.CpuCount)
	}
	if baseInfo.MemoryMb <= 0 {
		return sandboxResourceSpec{}, false, fmt.Errorf("base template %q returned invalid memoryMb=%d", baseInfo.TemplateName, baseInfo.MemoryMb)
	}

	spec := sandboxResourceSpec{
		CPUCount: baseInfo.CpuCount,
		MemoryMB: baseInfo.MemoryMb,
	}
	needsDerivedTemplate := false

	if env == nil {
		return spec, false, nil
	}

	cpuRaw := strings.TrimSpace(env.GetCPU())
	if cpuRaw != "" {
		cpuCount, err := ParseSandboxCPUCount(cpuRaw)
		if err != nil {
			if hasInstanceCPUOverride(env) {
				return sandboxResourceSpec{}, false, fmt.Errorf("invalid cpu override %q: %w", cpuRaw, err)
			}
			log.Warnf("invalid deployConfig.cpu=%q for env %s@%s, falling back to base cpu=%d: %v",
				cpuRaw, env.Name, env.Version, baseInfo.CpuCount, err)
		} else {
			spec.CPUCount = cpuCount
		}
	}

	memoryRaw := strings.TrimSpace(env.GetMemory())
	if memoryRaw != "" {
		memoryMB, err := ParseSandboxMemoryMB(memoryRaw)
		if err != nil {
			if hasInstanceMemoryOverride(env) {
				return sandboxResourceSpec{}, false, fmt.Errorf("invalid memory override %q: %w", memoryRaw, err)
			}
			log.Warnf("invalid deployConfig.memory=%q for env %s@%s, falling back to base memory=%dMi: %v",
				memoryRaw, env.Name, env.Version, baseInfo.MemoryMb, err)
		} else {
			spec.MemoryMB = memoryMB
		}
	}

	if spec.CPUCount != baseInfo.CpuCount || spec.MemoryMB != baseInfo.MemoryMb {
		needsDerivedTemplate = true
	}

	return spec, needsDerivedTemplate, nil
}

func buildDerivedSandboxTemplateName(baseInfo *sandboxtemplate.TemplateInfo, spec sandboxResourceSpec) string {
	versionNum := 0
	if baseInfo != nil && baseInfo.VersionNum > 0 {
		versionNum = baseInfo.VersionNum
	}
	return fmt.Sprintf("aenv-auto-base-v%d-c%d-m%d", versionNum, spec.CPUCount, spec.MemoryMB)
}

func derivedTemplateMatches(info, baseInfo *sandboxtemplate.TemplateInfo, spec sandboxResourceSpec) bool {
	if info == nil || baseInfo == nil {
		return false
	}
	if info.RefImage != baseInfo.RefImage {
		return false
	}
	if info.CpuCount != spec.CPUCount || info.MemoryMb != spec.MemoryMB {
		return false
	}
	if info.Port != baseInfo.Port {
		return false
	}
	if info.HealthCheckPort != baseInfo.HealthCheckPort {
		return false
	}
	if info.WarmUpReplica != 0 {
		return false
	}
	if info.TtlSeconds != baseInfo.TtlSeconds {
		return false
	}
	return true
}

func isTemplateNotFoundError(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(strings.ToLower(err.Error()), "not found")
}

func (s *SandboxEnvInstanceService) lockTemplateName(name string) func() {
	s.templateLockMu.Lock()
	lock := s.templateLocks[name]
	if lock == nil {
		lock = &sync.Mutex{}
		s.templateLocks[name] = lock
	}
	s.templateLockMu.Unlock()

	lock.Lock()
	return lock.Unlock
}

func (s *SandboxEnvInstanceService) resolveTemplateForCreate(env *backend.Env, templateName string) (string, error) {
	if !strings.EqualFold(templateName, "base") {
		if hasAnyInstanceResourceOverride(env) {
			return "", fmt.Errorf("custom cpu/memory overrides require sandbox_template=base")
		}
		return templateName, nil
	}

	templateClient, err := s.templateClientFactory()
	if err != nil {
		return "", fmt.Errorf("failed to initialize sandbox template client: %w", err)
	}

	baseInfo, err := templateClient.GetTemplate("base")
	if err != nil {
		return "", fmt.Errorf("failed to get base sandbox template: %w", err)
	}

	spec, needsDerivedTemplate, err := resolveSandboxResourceSpec(env, baseInfo)
	if err != nil {
		return "", err
	}
	if !needsDerivedTemplate {
		return "base", nil
	}

	derivedName := buildDerivedSandboxTemplateName(baseInfo, spec)
	unlock := s.lockTemplateName(derivedName)
	defer unlock()

	if info, err := templateClient.GetTemplate(derivedName); err == nil {
		if !derivedTemplateMatches(info, baseInfo, spec) {
			return "", fmt.Errorf("existing sandbox template %q does not match expected base image/resources", derivedName)
		}
		return derivedName, nil
	} else if !isTemplateNotFoundError(err) {
		return "", fmt.Errorf("failed to query derived sandbox template %q: %w", derivedName, err)
	}

	createOpts := sandboxtemplate.CreateTemplateOpts{
		Name:               derivedName,
		RefImage:           baseInfo.RefImage,
		VersionDescription: fmt.Sprintf("Auto-generated by AEnv from base template %s (version %d) with cpu=%d memory=%dMi", baseInfo.TemplateName, baseInfo.VersionNum, spec.CPUCount, spec.MemoryMB),
		CpuCount:           spec.CPUCount,
		MemoryMb:           spec.MemoryMB,
		Port:               baseInfo.Port,
		HealthCheckPort:    baseInfo.HealthCheckPort,
		WarmUpReplica:      0,
		TtlSeconds:         baseInfo.TtlSeconds,
	}

	info, err := templateClient.CreateTemplate(createOpts)
	if err != nil {
		if info, getErr := templateClient.GetTemplate(derivedName); getErr == nil {
			if !derivedTemplateMatches(info, baseInfo, spec) {
				return "", fmt.Errorf("derived sandbox template %q was created with unexpected configuration", derivedName)
			}
			return derivedName, nil
		}
		return "", fmt.Errorf("failed to create derived sandbox template %q: %w", derivedName, err)
	}

	if !derivedTemplateMatches(info, baseInfo, spec) {
		return "", fmt.Errorf("created sandbox template %q does not match expected base image/resources", derivedName)
	}

	log.Infof("created derived sandbox template: name=%s baseVersion=%d cpu=%d memory=%dMi", derivedName, baseInfo.VersionNum, spec.CPUCount, spec.MemoryMB)
	return derivedName, nil
}
