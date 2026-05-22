package service

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"api-service/models"

	backend "envhub/models"

	log "api-service/logger"
	sandbox "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go"
	sandboxtemplate "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go/template"
	"github.com/google/uuid"
)

const sandboxMetaKeyImage = "e2b.agents.kruise.io/image"

type sandboxTemplateLifecycleManager interface {
	GetTemplate(name string) (*sandboxtemplate.TemplateInfo, error)
	EnsureTemplateActive(ctx context.Context, name string) (*sandboxtemplate.TemplateInfo, error)
	EnsureTemplateInactiveNoWait(name string) (*sandboxtemplate.TemplateInfo, error)
}

type resolvedSandboxTemplate struct {
	Name     string
	UsesAuto bool
}

// SandboxEnvInstanceService implements EnvInstanceService using the sandbox SDK.
type SandboxEnvInstanceService struct {
	connectionConfig sandbox.ConnectionConfig
	Registry         *SandboxRegistry
	Store            SandboxStore
	getSandboxInfo   func(string, sandbox.ConnectionConfig) (*sandbox.SandboxInfo, error)
	templateManager  sandboxTemplateLifecycleManager

	// Local hot cache for live SDK objects (not serializable).
	mu        sync.RWMutex
	sandboxes map[string]sandbox.Sandbox
}

func NewSandboxEnvInstanceService(apiKey, apiURL string, store SandboxStore) *SandboxEnvInstanceService {
	config := newSandboxConnectionConfig(apiKey, apiURL)

	svc := &SandboxEnvInstanceService{
		connectionConfig: config,
		Store:            store,
		getSandboxInfo:   sandbox.GetSandboxInfo,
		templateManager:  NewSandboxTemplateService(apiKey, apiURL),
		sandboxes:        make(map[string]sandbox.Sandbox),
	}
	svc.Registry = NewSandboxRegistry(store, config)
	return svc
}

func (s *SandboxEnvInstanceService) CreateEnvInstance(req *backend.Env) (*models.EnvInstance, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	template := s.resolveTemplate(req)
	usesAutoTemplate := false
	timeout := s.resolveTimeout(req)
	requestedTTL := s.resolveTTLString(req)
	envVars := s.resolveEnvVars(req)
	servicePort := s.resolveServicePort(req)

	owner := ""
	if req.Owner != "" {
		owner = req.Owner
	}
	if o, ok := req.DeployConfig["owner"].(string); ok && o != "" {
		owner = o
	}

	// Check if user wants to connect to an existing sandbox
	instanceID, _ := req.DeployConfig["instance_id"].(string)

	var sb sandbox.Sandbox
	var sandboxID string
	var tunnelHeaders map[string]string
	connected := instanceID != ""

	if instanceID != "" {
		log.Infof("sandbox connect request: instance_id=%s timeout=%d", instanceID, timeout)
		connectedSb, err := sandbox.Connect(ctx, instanceID, timeout, s.connectionConfig)
		if err != nil {
			return nil, fmt.Errorf("failed to connect to sandbox %s: %w", instanceID, err)
		}
		sb = connectedSb
		sandboxID = connectedSb.GetSandboxID()
		tunnelHeaders = connectedSb.GetSandboxHeaders()
	} else {
		resolvedTemplate, err := s.resolveTemplateForCreate(ctx, req)
		if err != nil {
			return nil, err
		}
		template = resolvedTemplate.Name
		usesAutoTemplate = resolvedTemplate.UsesAuto

		meta := map[string]string{}
		if image := req.GetImage(); image != "" && !usesAutoTemplate {
			meta[sandboxMetaKeyImage] = image
		}
		if owner != "" {
			meta["owner"] = owner
		}

		opts := sandbox.CreateOptions{
			Template:         template,
			Timeout:          timeout,
			Metadata:         meta,
			EnvVars:          envVars,
			ConnectionConfig: s.connectionConfig,
		}

		mcpServers := s.resolveMcpConfig(req)
		if len(mcpServers) > 0 {
			opts.Mcp = mcpServers
		}

		log.Infof("sandbox create request: template=%s timeout=%d image=%s envVars=%v metadata=%v mcpServers=%d",
			opts.Template, opts.Timeout, meta[sandboxMetaKeyImage], opts.EnvVars, opts.Metadata, len(opts.Mcp))

		createdSb, err := sandbox.NewSandbox(ctx, opts)
		if err != nil {
			return nil, fmt.Errorf("failed to create sandbox: %w", err)
		}
		sb = createdSb
		sandboxID = createdSb.GetSandboxID()
		tunnelHeaders = createdSb.GetSandboxHeaders()
	}

	log.Infof("waiting for sandbox builtin readiness: id=%s connected=%v", sandboxID, connected)
	if err := WaitForSandboxReady(ctx, sb); err != nil {
		if !connected {
			if _, killErr := sb.Kill(); killErr != nil {
				log.Warnf("failed to kill sandbox %s after readiness failure: %v", sandboxID, killErr)
			}
		}
		return nil, fmt.Errorf("sandbox %s did not become ready: %w", sandboxID, err)
	}
	log.Infof("sandbox builtin readiness passed: id=%s", sandboxID)

	mcpURL := sb.GetMcpURL()
	if idx := strings.Index(mcpURL, "://"); idx >= 0 {
		rest := mcpURL[idx+3:]
		if strings.HasPrefix(rest, "https://") || strings.HasPrefix(rest, "http://") {
			mcpURL = rest
		}
	}
	storeInfo := &SandboxInstanceInfo{
		EnvName:       req.Name,
		EnvVersion:    req.Version,
		Owner:         owner,
		CreatedAt:     time.Now(),
		TTL:           requestedTTL,
		Template:      template,
		McpURL:        mcpURL,
		ServicePort:   servicePort,
		TunnelHeaders: tunnelHeaders,
	}
	storeTTL := time.Duration(timeout) * time.Second
	if err := s.Store.Save(ctx, sandboxID, storeInfo, storeTTL); err != nil {
		log.Warnf("failed to persist sandbox metadata to store: %v", err)
	}

	mcpToken := ""
	if token, tokenErr := sb.GetMcpToken(ctx); tokenErr == nil && token != "" {
		mcpToken = token
	} else {
		// MCP gateway requires a token but setupMcp was not called (no mcp_servers config).
		// Initialize the token manually so we can proxy requests to the gateway.
		mcpToken = s.initMcpGatewayToken(ctx, sb, sandboxID)
	}

	capabilities := GetCapabilitiesForTemplate(template)

	s.mu.Lock()
	s.sandboxes[sandboxID] = sb
	s.mu.Unlock()

	s.Registry.Register(sandboxID, sb, capabilities, template, mcpURL, servicePort, tunnelHeaders, mcpToken)

	instance := models.NewEnvInstanceWithStatus(
		sandboxID,
		req,
		models.EnvInstanceStatusRunning,
		mcpURL,
		strconv.Itoa(servicePort),
	)
	instance.McpURL = mcpURL
	instance.McpToken = mcpToken

	if req.DeployConfig != nil {
		if ownerStr, ok := req.DeployConfig["owner"].(string); ok && ownerStr != "" {
			instance.Owner = ownerStr
		}
		if ttl, ok := req.DeployConfig["ttl"].(string); ok {
			instance.TTL = ttl
		}
	}

	log.Infof("sandbox ready: id=%s template=%s mcpURL=%s connected=%v", sandboxID, template, mcpURL, connected)
	return instance, nil
}

func (s *SandboxEnvInstanceService) GetEnvInstance(id string) (*models.EnvInstance, error) {
	info, err := s.getSandboxInfo(id, s.connectionConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to get sandbox info: %w", err)
	}

	status := models.EnvInstanceStatusRunning
	if info.State == sandbox.SandboxStatePaused {
		status = models.EnvInstanceStatusTerminated
	}

	instance := &models.EnvInstance{
		ID:        info.SandboxID,
		Status:    status.String(),
		IP:        info.SandboxDomain,
		CreatedAt: info.StartedAt.Format("2006-01-02 15:04:05"),
		UpdatedAt: time.Now().Format("2006-01-02 15:04:05"),
	}

	if stored, err := s.Store.Get(context.Background(), id); err == nil && stored != nil {
		instance.Env = &backend.Env{Name: stored.EnvName, Version: stored.EnvVersion}
		instance.Owner = stored.Owner
		instance.TTL = stored.TTL
		if stored.McpURL != "" {
			instance.McpURL = stored.McpURL
			instance.IP = stored.McpURL
		}
	}
	if instance.TTL == "" {
		instance.TTL = ttlStringFromSandboxInfo(info)
	}

	return instance, nil
}

func (s *SandboxEnvInstanceService) DeleteEnvInstance(id string) error {
	ctx := context.Background()
	deletedInfo, err := s.Store.Get(ctx, id)
	if err != nil {
		log.Warnf("failed to get sandbox metadata before delete: %v", err)
	}

	s.mu.Lock()
	sb, hasSb := s.sandboxes[id]
	if hasSb {
		delete(s.sandboxes, id)
	}
	s.mu.Unlock()

	s.Registry.Unregister(id)
	if err := s.Store.Delete(ctx, id); err != nil {
		log.Warnf("failed to delete sandbox metadata from store: %v", err)
	}

	if hasSb {
		log.Infof("[DeleteEnvInstance] killing sandbox via live SDK object: id=%s", id)
		if _, err := sb.Kill(); err != nil {
			return fmt.Errorf("failed to kill sandbox: %w", err)
		}
	} else {
		log.Infof("[DeleteEnvInstance] killing sandbox via API (no live object): id=%s", id)
		if _, err := sandbox.KillSandbox(id, s.connectionConfig); err != nil {
			return fmt.Errorf("failed to kill sandbox: %w", err)
		}
	}

	s.deactivateTemplateAfterDelete(ctx, id, deletedInfo)
	log.Infof("sandbox deleted: id=%s", id)
	return nil
}

func (s *SandboxEnvInstanceService) deactivateTemplateAfterDelete(ctx context.Context, deletedID string, deletedInfo *SandboxInstanceInfo) {
	if s.templateManager == nil || deletedInfo == nil {
		return
	}

	template := strings.TrimSpace(deletedInfo.Template)
	if isDefaultSandboxTemplate(template) {
		return
	}

	items, err := s.Store.List(ctx, "")
	if err != nil {
		log.Warnf("failed to list sandbox metadata before deactivating template %s: %v", template, err)
		return
	}
	for id, info := range items {
		if id == deletedID || info == nil {
			continue
		}
		if strings.TrimSpace(info.Template) == template {
			log.Infof("skip deactivating sandbox template %s; still used by sandbox %s", template, id)
			return
		}
	}

	if _, err := s.templateManager.EnsureTemplateInactiveNoWait(template); err != nil {
		log.Warnf("failed to deactivate sandbox template %s after sandbox %s delete: %v", template, deletedID, err)
		return
	}
	log.Infof("sandbox template deactivated after last sandbox delete: template=%s sandbox=%s", template, deletedID)
}

func (s *SandboxEnvInstanceService) ListEnvInstances(envName string) ([]*models.EnvInstance, error) {
	items, err := s.Store.List(context.Background(), envName)
	if err != nil {
		return nil, fmt.Errorf("failed to list sandbox instances: %w", err)
	}

	instances := make([]*models.EnvInstance, 0, len(items))
	for id, info := range items {
		instances = append(instances, &models.EnvInstance{
			ID: id,
			Env: &backend.Env{
				Name:    info.EnvName,
				Version: info.EnvVersion,
			},
			Status:    models.EnvInstanceStatusRunning.String(),
			CreatedAt: info.CreatedAt.Format("2006-01-02 15:04:05"),
			UpdatedAt: time.Now().Format("2006-01-02 15:04:05"),
			TTL:       info.TTL,
			Owner:     info.Owner,
		})
	}
	return instances, nil
}

func (s *SandboxEnvInstanceService) Warmup(_ *backend.Env) error {
	return nil
}

func (s *SandboxEnvInstanceService) Cleanup() error {
	items, err := s.Store.List(context.Background(), "")
	if err != nil {
		return fmt.Errorf("failed to list sandbox instances for cleanup: %w", err)
	}

	var errs []error
	for id := range items {
		if err := s.DeleteEnvInstance(id); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("cleanup completed with %d errors", len(errs))
	}
	return nil
}

// initMcpGatewayToken generates a token and sets it in the sandbox's MCP gateway
// via command. This is needed when setupMcp was not called by the SDK (no mcp_servers
// config), but the gateway still requires authentication.
func (s *SandboxEnvInstanceService) initMcpGatewayToken(ctx context.Context, sb sandbox.Sandbox, sandboxID string) string {
	token := uuid.New().String()
	cmd := fmt.Sprintf("mcp-gateway gateway set-token %s", token)
	res, err := sb.Commands().Run(ctx, cmd, sandbox.CommandRunOpts{User: "user"})
	if err != nil {
		log.Warnf("failed to set MCP gateway token for sandbox %s: %v", sandboxID, err)
		return ""
	}
	if res.ExitCode != 0 {
		log.Warnf("mcp-gateway set-token failed for sandbox %s (exit=%d): %s", sandboxID, res.ExitCode, res.Stderr)
		return ""
	}
	log.Infof("MCP gateway token initialized for sandbox %s", sandboxID)
	return token
}

func (s *SandboxEnvInstanceService) resolveTemplate(env *backend.Env) string {
	if env == nil {
		return "base"
	}
	if dc := env.DeployConfig; dc != nil {
		if t, ok := dc["sandbox_template"].(string); ok && t != "" {
			return t
		}
	}
	return "base"
}

func isDefaultSandboxTemplate(template string) bool {
	switch strings.ToLower(strings.TrimSpace(template)) {
	case "", "base", "claude-code", "code-interpreter", "codex", "cursor", "mcp-gateway":
		return true
	default:
		return false
	}
}

func (s *SandboxEnvInstanceService) resolveTemplateForCreate(ctx context.Context, env *backend.Env) (resolvedSandboxTemplate, error) {
	template := s.resolveTemplate(env)
	resolved := resolvedSandboxTemplate{Name: template}

	if template != "base" {
		if s.templateManager == nil {
			return resolved, nil
		}
		if _, err := s.templateManager.EnsureTemplateActive(ctx, template); err != nil {
			return resolvedSandboxTemplate{}, fmt.Errorf("failed to activate sandbox template %q: %w", template, err)
		}
		return resolved, nil
	}

	if env == nil || env.GetImage() == "" || s.templateManager == nil {
		return resolved, nil
	}

	autoTemplate := autoSandboxTemplateName(env.Name, env.Version)
	info, err := s.templateManager.GetTemplate(autoTemplate)
	if err != nil {
		if IsSandboxTemplateNotFoundError(err) {
			previousTemplate := previousAutoSandboxTemplateName(env.Name, env.Version, env.Versions)
			if previousTemplate == "" {
				return resolved, nil
			}
			info, err = s.templateManager.GetTemplate(previousTemplate)
			if err != nil {
				if IsSandboxTemplateNotFoundError(err) {
					return resolved, nil
				}
				return resolvedSandboxTemplate{}, fmt.Errorf("failed to inspect previous auto sandbox template %q: %w", previousTemplate, err)
			}
			if info == nil || info.RefImage != env.GetImage() {
				return resolved, nil
			}
			if _, err := s.templateManager.EnsureTemplateActive(ctx, previousTemplate); err != nil {
				return resolvedSandboxTemplate{}, fmt.Errorf("failed to activate previous auto sandbox template %q: %w", previousTemplate, err)
			}
			return resolvedSandboxTemplate{Name: previousTemplate, UsesAuto: true}, nil
		}
		return resolvedSandboxTemplate{}, fmt.Errorf("failed to inspect auto sandbox template %q: %w", autoTemplate, err)
	}
	if info == nil {
		return resolved, nil
	}
	if info.RefImage != "" && info.RefImage != env.GetImage() {
		log.Warnf("auto sandbox template %s image mismatch: template=%s env=%s; falling back to base template image metadata",
			autoTemplate, info.RefImage, env.GetImage())
		return resolved, nil
	}

	if _, err := s.templateManager.EnsureTemplateActive(ctx, autoTemplate); err != nil {
		return resolvedSandboxTemplate{}, fmt.Errorf("failed to activate auto sandbox template %q: %w", autoTemplate, err)
	}
	return resolvedSandboxTemplate{Name: autoTemplate, UsesAuto: true}, nil
}

func autoSandboxTemplateName(envName, version string) string {
	const (
		maxLen = 63
	)
	base := sanitizeSandboxTemplateNamePart(envName)
	versionSuffix := strings.TrimSpace(version)
	if versionSuffix != "" {
		base += "-" + versionSuffix
	}
	base = strings.Trim(base, "-")
	if base == "" {
		base = "env"
	}
	if len(base) <= maxLen {
		return base
	}

	sum := sha1.Sum([]byte(envName + ":" + version))
	suffix := hex.EncodeToString(sum[:])[:10]
	if versionSuffix != "" && len(versionSuffix)+len(suffix)+2 < maxLen {
		keep := maxLen - len(versionSuffix) - len(suffix) - 2
		namePart := strings.Trim(sanitizeSandboxTemplateNamePart(envName), "-")
		if len(namePart) > keep {
			namePart = strings.Trim(namePart[:keep], "-")
		}
		if namePart == "" {
			namePart = "env"
		}
		return namePart + "-" + suffix + "-" + versionSuffix
	}

	keep := maxLen - len(suffix) - 1
	if keep < len("env") {
		keep = len("env")
	}
	base = strings.Trim(base[:keep], "-")
	if base == "" {
		base = "env"
	}
	return base + "-" + suffix
}

func previousAutoSandboxTemplateName(envName, currentVersion string, versions []string) string {
	previousVersion := previousEnvVersion(currentVersion, versions)
	if previousVersion == "" {
		return ""
	}
	return autoSandboxTemplateName(envName, previousVersion)
}

func previousEnvVersion(currentVersion string, versions []string) string {
	currentVersion = strings.TrimSpace(currentVersion)
	for i, version := range versions {
		if strings.TrimSpace(version) != currentVersion {
			continue
		}
		for _, candidate := range versions[i+1:] {
			candidate = strings.TrimSpace(candidate)
			if candidate != "" && candidate != currentVersion {
				return candidate
			}
		}
		return ""
	}
	return ""
}

func sanitizeSandboxTemplateNamePart(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	var b strings.Builder
	previousDash := false
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			previousDash = false
			continue
		}
		if !previousDash && b.Len() > 0 {
			b.WriteByte('-')
			previousDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func (s *SandboxEnvInstanceService) resolveTimeout(env *backend.Env) int {
	if dc := env.DeployConfig; dc != nil {
		if ttl, ok := dc["ttl"].(string); ok && ttl != "" {
			if d, err := time.ParseDuration(ttl); err == nil {
				return int(d.Seconds())
			}
		}
	}
	return 300
}

func (s *SandboxEnvInstanceService) resolveTTLString(env *backend.Env) string {
	if dc := env.DeployConfig; dc != nil {
		if ttl, ok := dc["ttl"].(string); ok {
			return ttl
		}
	}
	return ""
}

func ttlStringFromSandboxInfo(info *sandbox.SandboxInfo) string {
	if info == nil {
		return ""
	}
	duration := info.EndAt.Sub(info.StartedAt).Round(time.Second)
	if duration <= 0 {
		return ""
	}
	return duration.String()
}

func (s *SandboxEnvInstanceService) resolveEnvVars(env *backend.Env) map[string]string {
	if dc := env.DeployConfig; dc != nil {
		if raw, ok := dc["environment_variables"]; ok {
			switch v := raw.(type) {
			case map[string]string:
				return v
			case map[string]interface{}:
				result := make(map[string]string, len(v))
				for k, val := range v {
					if str, ok := val.(string); ok {
						result[k] = str
					}
				}
				return result
			}
		}
	}
	return nil
}

func (s *SandboxEnvInstanceService) resolveServicePort(env *backend.Env) int {
	if env == nil || env.DeployConfig == nil {
		return DefaultSandboxServicePort
	}
	rawService, ok := env.DeployConfig["service"]
	if !ok {
		return DefaultSandboxServicePort
	}
	serviceMap, ok := rawService.(map[string]interface{})
	if !ok {
		return DefaultSandboxServicePort
	}
	rawPort, ok := serviceMap["port"]
	if !ok {
		return DefaultSandboxServicePort
	}
	switch v := rawPort.(type) {
	case int:
		return normalizeSandboxServicePort(v)
	case int32:
		return normalizeSandboxServicePort(int(v))
	case int64:
		return normalizeSandboxServicePort(int(v))
	case float64:
		return normalizeSandboxServicePort(int(v))
	case string:
		if port, err := strconv.Atoi(v); err == nil {
			return normalizeSandboxServicePort(port)
		}
	}
	return DefaultSandboxServicePort
}

func (s *SandboxEnvInstanceService) resolveMcpConfig(env *backend.Env) []sandbox.McpServerConfig {
	if dc := env.DeployConfig; dc != nil {
		if raw, ok := dc["mcp_servers"]; ok {
			if servers, ok := raw.([]interface{}); ok {
				var configs []sandbox.McpServerConfig
				for _, srv := range servers {
					if m, ok := srv.(map[string]interface{}); ok {
						config := sandbox.McpServerConfig{}
						if name, ok := m["name"].(string); ok {
							config.Name = name
						}
						if desc, ok := m["description"].(string); ok {
							config.Description = desc
						}
						if t, ok := m["type"].(string); ok {
							config.Type = sandbox.MCPServerType(t)
						}
						if config.Type == sandbox.McpServerTypeStdio {
							if stdio, ok := m["stdio"].(map[string]interface{}); ok {
								sc := &sandbox.McpServerStdioConfig{}
								if cmd, ok := stdio["command"].(string); ok {
									sc.Command = cmd
								}
								config.Stdio = sc
							}
						}
						if config.Name != "" {
							configs = append(configs, config)
						}
					}
				}
				return configs
			}
		}
	}
	return nil
}
