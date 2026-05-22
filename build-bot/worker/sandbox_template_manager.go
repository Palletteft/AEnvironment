package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"

	sandbox "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go"
	sandboxtemplate "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go/template"
)

const (
	defaultSandboxTemplatePort          = uint32(49999)
	defaultSandboxTemplateWarmUpReplica = int32(1)
	defaultSandboxTemplateReadyPoll     = 2 * time.Second

	sandboxLiveAPIPath    = "/sandbox/live/"
	sandboxNonliveAPIPath = "/sandbox/nonlive/"

	sandboxLiveTunnelSecureDomain    = "sandbox-router.tunnel.sgw.shopee.io"
	sandboxLiveTunnelPublicDomain    = "sandbox-router-public.tunnel.sgw.shopee.io"
	sandboxNonliveTunnelSecureDomain = "sandbox-router.tunnel.sgw.test.shopee.io"
	sandboxNonliveTunnelPublicDomain = "sandbox-router-public.tunnel.sgw.test.shopee.io"
)

type sandboxTemplateClient interface {
	GetTemplate(name string) (*sandboxtemplate.TemplateInfo, error)
	CreateTemplate(opts sandboxtemplate.CreateTemplateOpts) (*sandboxtemplate.TemplateInfo, error)
	ChangeTemplateStatus(name string, status sandboxtemplate.TemplateStatus) error
}

type SDKSandboxTemplateManager struct {
	clientFactory func() (sandboxTemplateClient, error)
	pollInterval  time.Duration
}

func NewSDKSandboxTemplateManager(apiKey, apiURL string) *SDKSandboxTemplateManager {
	config := newSandboxConnectionConfig(apiKey, apiURL)
	return &SDKSandboxTemplateManager{
		clientFactory: func() (sandboxTemplateClient, error) {
			return sandboxtemplate.New(config)
		},
		pollInterval: defaultSandboxTemplateReadyPoll,
	}
}

func (m *SDKSandboxTemplateManager) EnsureAutoSandboxTemplate(ctx context.Context, t *Task, spec AutoSandboxTemplateSpec) error {
	spec.Name = strings.TrimSpace(spec.Name)
	spec.RefImage = strings.TrimSpace(spec.RefImage)
	if spec.Name == "" {
		return fmt.Errorf("template name is required")
	}
	if spec.RefImage == "" {
		return fmt.Errorf("template ref image is required")
	}

	cpuCount, err := parseSandboxCPUCount(spec.CPU)
	if err != nil {
		return err
	}
	memoryMB, err := parseSandboxMemoryMB(spec.Memory)
	if err != nil {
		return err
	}

	client, err := m.clientFactory()
	if err != nil {
		return fmt.Errorf("failed to initialize sandbox template client: %w", err)
	}

	info, err := client.GetTemplate(spec.Name)
	switch {
	case err == nil:
		if info == nil {
			if reusable := reusablePreviousAutoSandboxTemplate(client, spec); reusable != nil {
				t.appendLog(fmt.Sprintf("  Previous auto sandbox_template=%s has the same image; reusing it.", reusable.TemplateName))
				return nil
			}
			t.appendLog("  Template lookup returned empty result; creating it.")
			info, err = createAutoSandboxTemplate(client, spec, cpuCount, memoryMB)
			if err != nil {
				return err
			}
		} else if templateStatusIs(info, "deleted") {
			return fmt.Errorf("sandbox template %q is deleted", spec.Name)
		} else if spec.ReuseExistingTemplate {
			t.appendLog("  Existing user sandbox_template found; reusing it.")
			return nil
		} else if strings.TrimSpace(info.RefImage) != "" && strings.TrimSpace(info.RefImage) != spec.RefImage {
			return fmt.Errorf("sandbox template %q already exists with a different image: existing=%s new=%s", spec.Name, info.RefImage, spec.RefImage)
		} else {
			t.appendLog("  Existing template found; reusing it.")
		}
	case isSandboxTemplateNotFoundError(err):
		if reusable := reusablePreviousAutoSandboxTemplate(client, spec); reusable != nil {
			t.appendLog(fmt.Sprintf("  Previous auto sandbox_template=%s has the same image; reusing it.", reusable.TemplateName))
			return nil
		}
		t.appendLog("  Template does not exist; creating it.")
		info, err = createAutoSandboxTemplate(client, spec, cpuCount, memoryMB)
		if err != nil {
			return err
		}
	default:
		return fmt.Errorf("failed to get sandbox template %q: %w", spec.Name, err)
	}

	if templateStatusIs(info, "deleted") {
		return fmt.Errorf("sandbox template %q is deleted", spec.Name)
	}
	if templateShouldActivate(info) {
		t.appendLog("  Activating template for warm-up.")
		if err := client.ChangeTemplateStatus(spec.Name, sandboxtemplate.TemplateStatusActive); err != nil {
			return fmt.Errorf("failed to activate sandbox template %q: %w", spec.Name, err)
		}
	}

	if _, err := waitAutoSandboxTemplateReady(ctx, client, spec.Name, m.pollInterval); err != nil {
		return err
	}

	t.appendLog("  Deactivating template after warm-up.")
	if err := client.ChangeTemplateStatus(spec.Name, sandboxtemplate.TemplateStatusDeactivated); err != nil {
		return fmt.Errorf("failed to deactivate sandbox template %q: %w", spec.Name, err)
	}
	return nil
}

func reusablePreviousAutoSandboxTemplate(client sandboxTemplateClient, spec AutoSandboxTemplateSpec) *sandboxtemplate.TemplateInfo {
	previousName := strings.TrimSpace(spec.PreviousTemplateName)
	if previousName == "" || previousName == strings.TrimSpace(spec.Name) {
		return nil
	}
	info, err := client.GetTemplate(previousName)
	if err != nil || info == nil || templateStatusIs(info, "deleted") {
		return nil
	}
	if strings.TrimSpace(info.RefImage) != strings.TrimSpace(spec.RefImage) {
		return nil
	}
	return info
}

func createAutoSandboxTemplate(client sandboxTemplateClient, spec AutoSandboxTemplateSpec, cpuCount, memoryMB int32) (*sandboxtemplate.TemplateInfo, error) {
	info, err := client.CreateTemplate(sandboxtemplate.CreateTemplateOpts{
		Name:            spec.Name,
		RefImage:        spec.RefImage,
		CpuCount:        cpuCount,
		MemoryMb:        memoryMB,
		Port:            defaultSandboxTemplatePort,
		HealthCheckPort: defaultSandboxTemplatePort,
		WarmUpReplica:   normalizeAutoSandboxTemplateWarmUpReplica(spec.WarmUpReplica),
		TtlSeconds:      0,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create sandbox template %q: %w", spec.Name, err)
	}
	return info, nil
}

func normalizeAutoSandboxTemplateWarmUpReplica(warmUpReplica int32) int32 {
	if warmUpReplica <= 0 {
		return defaultSandboxTemplateWarmUpReplica
	}
	return warmUpReplica
}

func waitAutoSandboxTemplateReady(ctx context.Context, client sandboxTemplateClient, name string, pollInterval time.Duration) (*sandboxtemplate.TemplateInfo, error) {
	if pollInterval <= 0 {
		pollInterval = defaultSandboxTemplateReadyPoll
	}
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		info, err := client.GetTemplate(name)
		if err != nil {
			return nil, fmt.Errorf("failed to get sandbox template %q: %w", name, err)
		}
		if templateStatusIs(info, "deleted") {
			return nil, fmt.Errorf("sandbox template %q is deleted", name)
		}
		if sandboxTemplateReady(info) {
			return info, nil
		}

		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("sandbox template %q did not become ready: %w", name, ctx.Err())
		case <-ticker.C:
		}
	}
}

func newSandboxConnectionConfig(apiKey, apiURL string) sandbox.ConnectionConfig {
	config := sandbox.ConnectionConfig{
		APIKey: apiKey,
	}
	if apiURL != "" {
		config.APIURL = apiURL
	}

	config = sandbox.FillDefaultConnectionConfig(config)
	overrideSandboxTunnelDomainsFromAPIURL(&config, apiURL)
	return config
}

func overrideSandboxTunnelDomainsFromAPIURL(config *sandbox.ConnectionConfig, apiURL string) {
	if config == nil {
		return
	}

	normalizedAPIURL := strings.ToLower(strings.TrimSpace(apiURL))
	switch {
	case strings.Contains(normalizedAPIURL, sandboxLiveAPIPath):
		config.TunnelSecureDomain = sandboxLiveTunnelSecureDomain
		config.TunnelPublicDomain = sandboxLiveTunnelPublicDomain
	case strings.Contains(normalizedAPIURL, sandboxNonliveAPIPath):
		config.TunnelSecureDomain = sandboxNonliveTunnelSecureDomain
		config.TunnelPublicDomain = sandboxNonliveTunnelPublicDomain
	}
}

func parseSandboxCPUCount(raw string) (int32, error) {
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

func parseSandboxMemoryMB(raw string) (int32, error) {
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

func isSandboxTemplateNotFoundError(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(strings.ToLower(err.Error()), "not found")
}

func sandboxTemplateReady(info *sandboxtemplate.TemplateInfo) bool {
	if info == nil || info.EcpStatus == nil {
		return false
	}

	target := int(info.WarmUpReplica)
	if target <= 0 {
		target = int(defaultSandboxTemplateWarmUpReplica)
	}
	return info.EcpStatus.Ready && info.EcpStatus.WarmSizeAvailable >= target
}

func templateStatus(info *sandboxtemplate.TemplateInfo) string {
	if info == nil {
		return ""
	}
	if status := templateStatusFromReflect(info); status != "" {
		return status
	}

	data, err := json.Marshal(info)
	if err != nil {
		return ""
	}
	var raw map[string]interface{}
	if err := json.Unmarshal(data, &raw); err != nil {
		return ""
	}

	for key, rawValue := range raw {
		normalizedKey := normalizeTemplateStatus(key)
		if normalizedKey == "status" || normalizedKey == "templatestatus" {
			if value, ok := rawValue.(string); ok {
				return value
			}
			if rawValue != nil {
				return fmt.Sprintf("%v", rawValue)
			}
		}
	}
	return ""
}

func templateStatusFromReflect(info *sandboxtemplate.TemplateInfo) string {
	value := reflect.ValueOf(info)
	if value.Kind() == reflect.Ptr {
		value = value.Elem()
	}
	if !value.IsValid() || value.Kind() != reflect.Struct {
		return ""
	}
	for _, fieldName := range []string{"Status", "TemplateStatus"} {
		field := value.FieldByName(fieldName)
		if field.IsValid() && field.CanInterface() {
			return strings.TrimSpace(fmt.Sprintf("%v", field.Interface()))
		}
	}
	return ""
}

func templateShouldActivate(info *sandboxtemplate.TemplateInfo) bool {
	if info == nil {
		return false
	}
	if templateStatusIs(info, "deleted") || templateStatusIs(info, "active") {
		return false
	}
	return templateStatusIs(info, "deactivated") || !sandboxTemplateReady(info)
}

func normalizeTemplateStatus(status string) string {
	status = strings.ToLower(strings.TrimSpace(status))
	status = strings.ReplaceAll(status, "_", "")
	status = strings.ReplaceAll(status, "-", "")
	return status
}

func templateStatusIs(info *sandboxtemplate.TemplateInfo, expected string) bool {
	return normalizeTemplateStatus(templateStatus(info)) == normalizeTemplateStatus(expected)
}
