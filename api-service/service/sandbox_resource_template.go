package service

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"

	log "api-service/logger"
	sandbox "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go"
	sandboxtemplate "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go/template"
)

const (
	defaultSandboxTemplatePort          = uint32(49999)
	defaultSandboxTemplateWarmUpReplica = int32(1)
	defaultSandboxTemplateReadyPoll     = 2 * time.Second
	defaultSandboxTemplateMaxReadyPoll  = 30 * time.Second
	defaultSandboxTemplateRecoveryAfter = 3 * time.Minute
	defaultSandboxTemplateMaxRecoveries = 3
)

type sandboxTemplateClient interface {
	GetTemplate(name string) (*sandboxtemplate.TemplateInfo, error)
	CreateTemplate(opts sandboxtemplate.CreateTemplateOpts) (*sandboxtemplate.TemplateInfo, error)
	ChangeTemplateStatus(name string, status sandboxtemplate.TemplateStatus) error
	DeleteTemplate(name string) error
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

type SandboxTemplateReadyWaitOptions struct {
	InitialBackoff      time.Duration
	MaxBackoff          time.Duration
	RecoveryAfter       time.Duration
	MaxRecoveryAttempts int
}

func DefaultSandboxTemplateReadyWaitOptions() SandboxTemplateReadyWaitOptions {
	return SandboxTemplateReadyWaitOptions{
		InitialBackoff:      defaultSandboxTemplateReadyPoll,
		MaxBackoff:          defaultSandboxTemplateMaxReadyPoll,
		RecoveryAfter:       defaultSandboxTemplateRecoveryAfter,
		MaxRecoveryAttempts: defaultSandboxTemplateMaxRecoveries,
	}
}

func NewSandboxTemplateService(apiKey, apiURL string) *SandboxTemplateService {
	config := newSandboxConnectionConfig(apiKey, apiURL)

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

func SandboxTemplateStatus(info *sandboxtemplate.TemplateInfo) string {
	if info == nil {
		return ""
	}
	if status := sandboxTemplateStatusFromReflect(info); status != "" {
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
		normalizedKey := normalizeSandboxTemplateStatus(key)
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

func sandboxTemplateStatusFromReflect(info *sandboxtemplate.TemplateInfo) string {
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

func sandboxTemplateShouldActivate(info *sandboxtemplate.TemplateInfo) bool {
	if info == nil {
		return false
	}
	if SandboxTemplateStatusIs(info, "deleted") || SandboxTemplateStatusIs(info, "active") {
		return false
	}
	return SandboxTemplateStatusIs(info, "deactivated") || !SandboxTemplateReady(info)
}

func sandboxTemplateShouldDeactivate(info *sandboxtemplate.TemplateInfo) bool {
	if info == nil || SandboxTemplateStatusIs(info, "deleted") || SandboxTemplateStatusIs(info, "deactivated") {
		return false
	}
	if status := SandboxTemplateStatus(info); status != "" {
		return SandboxTemplateStatusIs(info, "active")
	}
	return SandboxTemplateReady(info)
}

func normalizeSandboxTemplateStatus(status string) string {
	status = strings.ToLower(strings.TrimSpace(status))
	status = strings.ReplaceAll(status, "_", "")
	status = strings.ReplaceAll(status, "-", "")
	return status
}

func SandboxTemplateStatusIs(info *sandboxtemplate.TemplateInfo, expected string) bool {
	return normalizeSandboxTemplateStatus(SandboxTemplateStatus(info)) == normalizeSandboxTemplateStatus(expected)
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

func (s *SandboxTemplateService) CreateTemplateAndWaitReady(ctx context.Context, spec SandboxTemplateCreateSpec) (*sandboxtemplate.TemplateInfo, error) {
	info, err := s.CreateTemplate(spec)
	if err != nil {
		return nil, err
	}
	if info == nil || strings.TrimSpace(info.TemplateName) == "" {
		return nil, fmt.Errorf("created sandbox template returned empty name")
	}
	return s.WaitTemplateReadyWithRecovery(ctx, info.TemplateName, DefaultSandboxTemplateReadyWaitOptions())
}

func (s *SandboxTemplateService) ChangeTemplateStatus(name string, status sandboxtemplate.TemplateStatus) error {
	templateName := strings.TrimSpace(name)
	if templateName == "" {
		return &SandboxTemplateValidationError{Message: "name is required"}
	}

	client, err := s.clientFactory()
	if err != nil {
		return fmt.Errorf("failed to initialize sandbox template client: %w", err)
	}
	if err := client.ChangeTemplateStatus(templateName, status); err != nil {
		return fmt.Errorf("failed to change sandbox template %q status: %w", templateName, err)
	}
	return nil
}

func (s *SandboxTemplateService) DeleteTemplate(name string) error {
	templateName := strings.TrimSpace(name)
	if templateName == "" {
		return &SandboxTemplateValidationError{Message: "name is required"}
	}

	client, err := s.clientFactory()
	if err != nil {
		return fmt.Errorf("failed to initialize sandbox template client: %w", err)
	}
	if err := client.DeleteTemplate(templateName); err != nil {
		return fmt.Errorf("failed to delete sandbox template %q: %w", templateName, err)
	}
	return nil
}

func (s *SandboxTemplateService) DeleteTemplateAfterDeactivate(name string) error {
	templateName := strings.TrimSpace(name)
	if templateName == "" {
		return &SandboxTemplateValidationError{Message: "name is required"}
	}

	info, err := s.GetTemplate(templateName)
	if err != nil {
		if IsSandboxTemplateNotFoundError(err) {
			return nil
		}
		return err
	}
	if info != nil && SandboxTemplateStatusIs(info, "deleted") {
		return nil
	}
	if info != nil && !SandboxTemplateStatusIs(info, "deactivated") {
		if err := s.ChangeTemplateStatus(templateName, sandboxtemplate.TemplateStatusDeactivated); err != nil {
			return err
		}
	}
	return s.DeleteTemplate(templateName)
}

func (s *SandboxTemplateService) EnsureTemplateActive(ctx context.Context, name string) (*sandboxtemplate.TemplateInfo, error) {
	templateName := strings.TrimSpace(name)
	if templateName == "" {
		return nil, &SandboxTemplateValidationError{Message: "name is required"}
	}

	info, err := s.GetTemplate(templateName)
	if err != nil {
		return nil, err
	}
	if SandboxTemplateStatusIs(info, "deleted") {
		return nil, fmt.Errorf("sandbox template %q is deleted", templateName)
	}
	if sandboxTemplateShouldActivate(info) {
		if err := s.ChangeTemplateStatus(templateName, sandboxtemplate.TemplateStatusActive); err != nil {
			return nil, err
		}
	}
	return s.WaitTemplateReady(ctx, templateName, defaultSandboxTemplateReadyPoll)
}

func (s *SandboxTemplateService) EnsureTemplateInactive(ctx context.Context, name string) (*sandboxtemplate.TemplateInfo, error) {
	templateName := strings.TrimSpace(name)
	if templateName == "" {
		return nil, &SandboxTemplateValidationError{Message: "name is required"}
	}

	info, err := s.GetTemplate(templateName)
	if err != nil {
		return nil, err
	}
	if SandboxTemplateStatusIs(info, "deleted") {
		return nil, fmt.Errorf("sandbox template %q is deleted", templateName)
	}
	if !sandboxTemplateShouldDeactivate(info) {
		return info, nil
	}
	if !SandboxTemplateReady(info) {
		info, err = s.WaitTemplateReady(ctx, templateName, defaultSandboxTemplateReadyPoll)
		if err != nil {
			return nil, err
		}
	}
	if err := s.ChangeTemplateStatus(templateName, sandboxtemplate.TemplateStatusDeactivated); err != nil {
		return nil, err
	}
	return s.GetTemplate(templateName)
}

func (s *SandboxTemplateService) EnsureTemplateInactiveNoWait(name string) (*sandboxtemplate.TemplateInfo, error) {
	templateName := strings.TrimSpace(name)
	if templateName == "" {
		return nil, &SandboxTemplateValidationError{Message: "name is required"}
	}

	info, err := s.GetTemplate(templateName)
	if err != nil {
		return nil, err
	}
	if SandboxTemplateStatusIs(info, "deleted") {
		return nil, fmt.Errorf("sandbox template %q is deleted", templateName)
	}
	if sandboxTemplateShouldDeactivate(info) {
		if err := s.ChangeTemplateStatus(templateName, sandboxtemplate.TemplateStatusDeactivated); err != nil {
			return nil, err
		}
		return s.GetTemplate(templateName)
	}
	return info, nil
}

func (s *SandboxTemplateService) WaitTemplateReady(ctx context.Context, name string, pollInterval time.Duration) (*sandboxtemplate.TemplateInfo, error) {
	opts := DefaultSandboxTemplateReadyWaitOptions()
	opts.InitialBackoff = pollInterval
	opts.MaxBackoff = pollInterval
	opts.RecoveryAfter = 0
	opts.MaxRecoveryAttempts = 0
	return s.WaitTemplateReadyWithRecovery(ctx, name, opts)
}

func (s *SandboxTemplateService) WaitTemplateReadyWithRecovery(ctx context.Context, name string, opts SandboxTemplateReadyWaitOptions) (*sandboxtemplate.TemplateInfo, error) {
	templateName := strings.TrimSpace(name)
	if templateName == "" {
		return nil, &SandboxTemplateValidationError{Message: "name is required"}
	}
	if opts.InitialBackoff <= 0 {
		opts.InitialBackoff = defaultSandboxTemplateReadyPoll
	}
	if opts.MaxBackoff <= 0 {
		opts.MaxBackoff = defaultSandboxTemplateMaxReadyPoll
	}
	if opts.MaxBackoff < opts.InitialBackoff {
		opts.MaxBackoff = opts.InitialBackoff
	}

	backoff := opts.InitialBackoff
	startedAt := time.Now()
	lastRecoveryAt := startedAt
	recoveryAttempts := 0
	var lastInfo *sandboxtemplate.TemplateInfo
	var lastRecoveryErr error

	for {
		info, err := s.GetTemplate(templateName)
		if err != nil {
			return nil, err
		}
		lastInfo = info
		if SandboxTemplateStatusIs(info, "deleted") {
			return nil, fmt.Errorf("sandbox template %q is deleted", templateName)
		}
		if SandboxTemplateReady(info) {
			return info, nil
		}

		if opts.RecoveryAfter > 0 &&
			opts.MaxRecoveryAttempts > 0 &&
			recoveryAttempts < opts.MaxRecoveryAttempts &&
			time.Since(lastRecoveryAt) >= opts.RecoveryAfter {
			recoveryAttempts++
			lastRecoveryAt = time.Now()
			log.Infof("sandbox template %s not ready; recovery attempt %d/%d via deactivate/activate; last=%s",
				templateName, recoveryAttempts, opts.MaxRecoveryAttempts, formatSandboxTemplateReadyState(info))
			if err := s.reactivateTemplate(templateName); err != nil {
				lastRecoveryErr = err
				log.Warnf("sandbox template %s recovery attempt %d/%d failed: %v",
					templateName, recoveryAttempts, opts.MaxRecoveryAttempts, err)
			}
			backoff = opts.InitialBackoff
		}

		select {
		case <-ctx.Done():
			message := fmt.Sprintf(
				"sandbox template %q did not become ready after %s: %v; last=%s",
				templateName,
				time.Since(startedAt).Round(time.Second),
				ctx.Err(),
				formatSandboxTemplateReadyState(lastInfo),
			)
			if lastRecoveryErr != nil {
				message += fmt.Sprintf("; last recovery error=%v", lastRecoveryErr)
			}
			return nil, fmt.Errorf("%s", message)
		case <-time.After(backoff):
			backoff = nextSandboxTemplateReadyBackoff(backoff, opts.MaxBackoff)
		}
	}
}

func (s *SandboxTemplateService) reactivateTemplate(templateName string) error {
	if err := s.ChangeTemplateStatus(templateName, sandboxtemplate.TemplateStatusDeactivated); err != nil {
		return fmt.Errorf("failed to deactivate sandbox template %q for recovery: %w", templateName, err)
	}
	if err := s.ChangeTemplateStatus(templateName, sandboxtemplate.TemplateStatusActive); err != nil {
		return fmt.Errorf("failed to activate sandbox template %q for recovery: %w", templateName, err)
	}
	return nil
}

func nextSandboxTemplateReadyBackoff(current, max time.Duration) time.Duration {
	if current <= 0 {
		current = defaultSandboxTemplateReadyPoll
	}
	next := current * 2
	if next > max {
		return max
	}
	return next
}

func formatSandboxTemplateReadyState(info *sandboxtemplate.TemplateInfo) string {
	if info == nil {
		return "<nil>"
	}
	status := SandboxTemplateStatus(info)
	if status == "" {
		status = "unknown"
	}
	if info.EcpStatus == nil {
		return fmt.Sprintf("status=%s ready=false ecp_status=<nil>", status)
	}
	target := int(info.WarmUpReplica)
	if target <= 0 {
		target = int(defaultSandboxTemplateWarmUpReplica)
	}
	return fmt.Sprintf(
		"status=%s ready=%v warm=%d/%d",
		status,
		info.EcpStatus.Ready,
		info.EcpStatus.WarmSizeAvailable,
		target,
	)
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
