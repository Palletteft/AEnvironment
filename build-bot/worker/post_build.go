package worker

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultCosignCommand = "cosign-shopee-live"
	DefaultCosignKey     = "shopeekms://image-cosign-key"
)

type ImageSigner interface {
	SignImage(ctx context.Context, t *Task, image string) error
}

type CosignImageSigner struct {
	Command string
	Key     string
}

func NewCosignImageSigner(command, key string) *CosignImageSigner {
	command = strings.TrimSpace(command)
	if command == "" {
		command = DefaultCosignCommand
	}
	key = strings.TrimSpace(key)
	if key == "" {
		key = DefaultCosignKey
	}
	return &CosignImageSigner{Command: command, Key: key}
}

func (s *CosignImageSigner) SignImage(ctx context.Context, t *Task, image string) error {
	if s == nil {
		return nil
	}
	image = strings.TrimSpace(image)
	if image == "" {
		return fmt.Errorf("image is required")
	}
	t.appendLog(fmt.Sprintf("  Running: %s sign --key %s --yes %s", s.Command, s.Key, image))
	cmd := exec.CommandContext(ctx, s.Command, "sign", "--key", s.Key, "--yes", image)
	return streamCommand(t, cmd)
}

type AutoSandboxTemplateSpec struct {
	Name                  string
	RefImage              string
	CPU                   string
	Memory                string
	Port                  uint32
	ReuseExistingTemplate bool
}

type AutoSandboxTemplateManager interface {
	EnsureAutoSandboxTemplate(ctx context.Context, t *Task, spec AutoSandboxTemplateSpec) error
}

type buildEnvArtifact struct {
	Type    string `json:"type"`
	Content string `json:"content"`
}

type buildEnvDetail struct {
	Name         string                 `json:"name"`
	Version      string                 `json:"version"`
	Artifacts    []buildEnvArtifact     `json:"artifacts"`
	DeployConfig map[string]interface{} `json:"deploy_config"`
}

func (e *buildEnvDetail) UnmarshalJSON(data []byte) error {
	type alias buildEnvDetail
	var raw struct {
		alias
		DeployConfigCamel map[string]interface{} `json:"deployConfig"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*e = buildEnvDetail(raw.alias)
	if e.DeployConfig == nil {
		e.DeployConfig = raw.DeployConfigCamel
	}
	return nil
}

func (e *buildEnvDetail) GetImage() string {
	if e == nil {
		return ""
	}
	for _, artifact := range e.Artifacts {
		if strings.EqualFold(artifact.Type, "image") {
			return strings.TrimSpace(artifact.Content)
		}
	}
	return ""
}

func (e *buildEnvDetail) HasUserSandboxTemplate() bool {
	return deployConfigString(e.DeployConfig, "sandbox_template") != ""
}

func (p *Pool) signBuiltImage(ctx context.Context, t *Task, workDir string) (*buildEnvDetail, string, error) {
	env, image, err := p.fetchBuiltImage(ctx, t.EnvName, t.Version, workDir)
	if err != nil {
		return nil, "", err
	}

	t.appendLog(fmt.Sprintf("  Built image: %s", image))
	if p.imageSigner == nil {
		t.appendLog("  No image signer configured; skipping image signing.")
		return env, image, nil
	}
	if err := p.imageSigner.SignImage(ctx, t, image); err != nil {
		return nil, "", err
	}
	t.appendLog("  Image signing complete.")
	return env, image, nil
}

func (p *Pool) fetchBuiltImage(ctx context.Context, envName, version, workDir string) (*buildEnvDetail, string, error) {
	if env, err := loadBuildEnvDetailFromConfig(workDir, envName, version); err == nil {
		if image := env.GetImage(); image != "" {
			return env, image, nil
		}
	}

	const (
		maxAttempts = 6
		pollDelay   = 5 * time.Second
	)

	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		env, err := p.fetchEnvDetail(ctx, envName, version)
		if err == nil {
			if image := env.GetImage(); image != "" {
				return env, image, nil
			}
			lastErr = fmt.Errorf("env %s@%s has no image artifact after build", envName, version)
		} else {
			lastErr = err
		}

		if attempt == maxAttempts {
			break
		}
		select {
		case <-ctx.Done():
			return nil, "", fmt.Errorf("fetch built image cancelled: %w", ctx.Err())
		case <-time.After(pollDelay):
		}
	}
	return nil, "", lastErr
}

func (p *Pool) ensureAutoSandboxTemplate(ctx context.Context, t *Task, env *buildEnvDetail, image string) error {
	if env == nil {
		return fmt.Errorf("env detail is required")
	}
	if p.templateManager == nil {
		return fmt.Errorf("auto sandbox template manager is not configured")
	}

	templateName := ""
	reuseExisting := false
	if env.HasUserSandboxTemplate() {
		templateName = deployConfigString(env.DeployConfig, "sandbox_template")
		t.appendLog(fmt.Sprintf("  User sandbox_template=%s found; ensuring it exists.", templateName))
		reuseExisting = true
	} else {
		templateName = AutoSandboxTemplateName(env.Name, env.Version)
	}

	spec := AutoSandboxTemplateSpec{
		Name:                  templateName,
		RefImage:              image,
		CPU:                   deployConfigString(env.DeployConfig, "cpu"),
		Memory:                deployConfigString(env.DeployConfig, "memory"),
		Port:                  deployConfigServicePort(env.DeployConfig),
		ReuseExistingTemplate: reuseExisting,
	}
	if strings.TrimSpace(spec.CPU) == "" {
		return fmt.Errorf("deploy_config.cpu is required for auto sandbox template")
	}
	if strings.TrimSpace(spec.Memory) == "" {
		return fmt.Errorf("deploy_config.memory is required for auto sandbox template")
	}

	t.appendLog(fmt.Sprintf("  Auto template: %s", spec.Name))
	t.appendLog(fmt.Sprintf("  CPU: %s  Memory: %s  Port: %d  HealthCheckPort: %d  WarmUpReplica: 1", spec.CPU, spec.Memory, spec.Port, spec.Port))
	if err := p.templateManager.EnsureAutoSandboxTemplate(ctx, t, spec); err != nil {
		return err
	}
	t.appendLog("  Auto sandbox template is ready and deactivated.")
	return nil
}

func (p *Pool) fetchEnvDetail(ctx context.Context, name, version string) (*buildEnvDetail, error) {
	if strings.TrimSpace(p.envhubBase) == "" {
		return nil, fmt.Errorf("envhub base URL is required to fetch built env detail")
	}

	endpoint := fmt.Sprintf("%s/env-detail?name=%s&version=%s",
		strings.TrimRight(p.envhubBase, "/"),
		url.QueryEscape(name),
		url.QueryEscape(version),
	)
	resp, err := p.envhubGet(ctx, endpoint)
	if err != nil {
		return nil, fmt.Errorf("env-detail request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("env-detail read body failed: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("env-detail returned HTTP %d: %s", resp.StatusCode, truncate(string(body), 400))
	}

	var parsed struct {
		Success bool           `json:"success"`
		Code    int            `json:"code"`
		Message string         `json:"message"`
		Data    buildEnvDetail `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("env-detail decode failed: %w", err)
	}
	if !parsed.Success || parsed.Code != 0 {
		msg := strings.TrimSpace(parsed.Message)
		if msg == "" {
			msg = fmt.Sprintf("code=%d", parsed.Code)
		}
		return nil, fmt.Errorf("env-detail failed: %s", msg)
	}
	if parsed.Data.Name == "" {
		parsed.Data.Name = name
	}
	if parsed.Data.Version == "" {
		parsed.Data.Version = version
	}
	return &parsed.Data, nil
}

func loadBuildEnvDetailFromConfig(workDir, envName, version string) (*buildEnvDetail, error) {
	workDir = strings.TrimSpace(workDir)
	if workDir == "" {
		return nil, fmt.Errorf("work dir is required")
	}

	data, err := os.ReadFile(filepath.Join(workDir, "config.json"))
	if err != nil {
		return nil, err
	}

	var env buildEnvDetail
	if err := json.Unmarshal(data, &env); err != nil {
		return nil, err
	}
	if env.Name == "" {
		env.Name = envName
	}
	if env.Version == "" {
		env.Version = version
	}
	return &env, nil
}

func deployConfigString(config map[string]interface{}, key string) string {
	if config == nil {
		return ""
	}
	value, ok := config[key]
	if !ok || value == nil {
		return ""
	}
	switch v := value.(type) {
	case string:
		return strings.TrimSpace(v)
	default:
		return strings.TrimSpace(fmt.Sprintf("%v", v))
	}
}

func deployConfigServicePort(config map[string]interface{}) uint32 {
	if config == nil {
		return defaultSandboxTemplatePort
	}
	rawService, ok := config["service"]
	if !ok || rawService == nil {
		return defaultSandboxTemplatePort
	}
	service, ok := rawService.(map[string]interface{})
	if !ok {
		return defaultSandboxTemplatePort
	}
	rawPort, ok := service["port"]
	if !ok || rawPort == nil {
		return defaultSandboxTemplatePort
	}

	var port int
	switch v := rawPort.(type) {
	case int:
		port = v
	case int32:
		port = int(v)
	case int64:
		port = int(v)
	case float64:
		port = int(v)
	case string:
		parsed, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return defaultSandboxTemplatePort
		}
		port = parsed
	default:
		return defaultSandboxTemplatePort
	}
	if port <= 0 || port > int(^uint16(0)) {
		return defaultSandboxTemplatePort
	}
	return uint32(port)
}

func AutoSandboxTemplateName(envName, version string) string {
	const (
		prefix = "aenv"
		maxLen = 63
	)
	base := prefix + "-" + sanitizeSandboxTemplateNamePart(envName)
	if v := sanitizeSandboxTemplateNamePart(version); v != "" {
		base += "-" + v
	}
	base = strings.Trim(base, "-")
	if base == "" {
		base = prefix + "-env"
	}
	if len(base) <= maxLen {
		return base
	}

	sum := sha1.Sum([]byte(envName + ":" + version))
	suffix := hex.EncodeToString(sum[:])[:10]
	keep := maxLen - len(suffix) - 1
	if keep < len(prefix) {
		keep = len(prefix)
	}
	base = strings.Trim(base[:keep], "-")
	if base == "" {
		base = prefix
	}
	return base + "-" + suffix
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
