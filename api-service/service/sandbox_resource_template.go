package service

import (
	"fmt"
	"strconv"
	"strings"

	sandbox "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go"
	sandboxtemplate "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go/template"
)

const (
	defaultSandboxTemplatePort          = uint32(49999)
	defaultSandboxTemplateWarmUpReplica = int32(1)
)

type sandboxTemplateClient interface {
	GetTemplate(name string) (*sandboxtemplate.TemplateInfo, error)
	CreateTemplate(opts sandboxtemplate.CreateTemplateOpts) (*sandboxtemplate.TemplateInfo, error)
}

type SandboxTemplateCreateSpec struct {
	Name            string
	RefImage        string
	CPU             string
	Memory          string
	Port            uint32
	HealthCheckPort uint32
	WarmUpReplica   int32
	TTLSeconds      int32
}

type SandboxTemplateValidationError struct {
	Message string
}

func (e *SandboxTemplateValidationError) Error() string {
	return e.Message
}

type SandboxTemplateService struct {
	clientFactory func() (sandboxTemplateClient, error)
}

func NewSandboxTemplateService(apiKey, apiURL string) *SandboxTemplateService {
	config := sandbox.ConnectionConfig{
		APIKey: apiKey,
	}
	if apiURL != "" {
		config.APIURL = apiURL
	}

	return &SandboxTemplateService{
		clientFactory: newSandboxTemplateClientFactory(config),
	}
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

func normalizeSandboxTemplatePort(port uint32) uint32 {
	if port == 0 {
		return defaultSandboxTemplatePort
	}
	return port
}

func normalizeSandboxTemplateWarmUpReplica(warmUpReplica int32) int32 {
	if warmUpReplica <= 0 {
		return defaultSandboxTemplateWarmUpReplica
	}
	return warmUpReplica
}

func IsSandboxTemplateNotFoundError(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(strings.ToLower(err.Error()), "not found")
}

func SandboxTemplateReady(info *sandboxtemplate.TemplateInfo) bool {
	if info == nil || info.EcpStatus == nil {
		return false
	}

	target := int(info.WarmUpReplica)
	if target <= 0 {
		target = int(defaultSandboxTemplateWarmUpReplica)
	}
	return info.EcpStatus.Ready && info.EcpStatus.WarmSizeAvailable >= target
}

func (s *SandboxTemplateService) CreateTemplate(spec SandboxTemplateCreateSpec) (*sandboxtemplate.TemplateInfo, error) {
	name := strings.TrimSpace(spec.Name)
	if name == "" {
		return nil, &SandboxTemplateValidationError{Message: "name is required"}
	}

	refImage := strings.TrimSpace(spec.RefImage)
	if refImage == "" {
		return nil, &SandboxTemplateValidationError{Message: "ref_image is required"}
	}

	if spec.WarmUpReplica < 0 {
		return nil, &SandboxTemplateValidationError{Message: "warm_up_replica must be >= 0"}
	}
	if spec.TTLSeconds < 0 {
		return nil, &SandboxTemplateValidationError{Message: "ttl_seconds must be >= 0"}
	}

	cpuCount, err := ParseSandboxCPUCount(spec.CPU)
	if err != nil {
		return nil, &SandboxTemplateValidationError{Message: err.Error()}
	}

	memoryMB, err := ParseSandboxMemoryMB(spec.Memory)
	if err != nil {
		return nil, &SandboxTemplateValidationError{Message: err.Error()}
	}

	client, err := s.clientFactory()
	if err != nil {
		return nil, fmt.Errorf("failed to initialize sandbox template client: %w", err)
	}

	opts := sandboxtemplate.CreateTemplateOpts{
		Name:            name,
		RefImage:        refImage,
		CpuCount:        cpuCount,
		MemoryMb:        memoryMB,
		Port:            normalizeSandboxTemplatePort(spec.Port),
		HealthCheckPort: normalizeSandboxTemplatePort(spec.HealthCheckPort),
		WarmUpReplica:   normalizeSandboxTemplateWarmUpReplica(spec.WarmUpReplica),
		TtlSeconds:      spec.TTLSeconds,
	}

	info, err := client.CreateTemplate(opts)
	if err != nil {
		return nil, fmt.Errorf("failed to create sandbox template %q: %w", name, err)
	}
	return info, nil
}

func (s *SandboxTemplateService) GetTemplate(name string) (*sandboxtemplate.TemplateInfo, error) {
	templateName := strings.TrimSpace(name)
	if templateName == "" {
		return nil, &SandboxTemplateValidationError{Message: "name is required"}
	}

	client, err := s.clientFactory()
	if err != nil {
		return nil, fmt.Errorf("failed to initialize sandbox template client: %w", err)
	}

	info, err := client.GetTemplate(templateName)
	if err != nil {
		return nil, fmt.Errorf("failed to get sandbox template %q: %w", templateName, err)
	}
	return info, nil
}
