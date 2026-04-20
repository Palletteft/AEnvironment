package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	log "api-service/logger"
	sandbox "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go"
	"github.com/mark3labs/mcp-go/mcp"
)

const (
	SandboxToolPrefix         = "sandbox_"
	SandboxBuiltinAnnotation  = "sandbox_builtin"
	CapabilityCommands        = "commands"
	CapabilityFilesystem      = "filesystem"
	CapabilityCodeInterpreter = "code_interpreter"
	DefaultSandboxServicePort = 8081
)

var TemplateCapabilities = map[string][]string{
	"base":             {CapabilityCommands, CapabilityFilesystem},
	"mcp-gateway":      {CapabilityCommands, CapabilityFilesystem},
	"code-interpreter": {CapabilityCommands, CapabilityFilesystem, CapabilityCodeInterpreter},
}

func IsSandboxBuiltinTool(name string) bool {
	return strings.HasPrefix(name, SandboxToolPrefix)
}

func GetCapabilitiesForTemplate(template string) []string {
	if caps, ok := TemplateCapabilities[template]; ok {
		return caps
	}
	return []string{CapabilityCommands, CapabilityFilesystem}
}

func GetCapabilitiesFromDeployConfig(deployConfig map[string]interface{}) []string {
	if deployConfig == nil {
		return nil
	}
	raw, ok := deployConfig["sandbox_capabilities"]
	if !ok {
		return nil
	}
	switch v := raw.(type) {
	case []string:
		return v
	case []interface{}:
		caps := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				caps = append(caps, s)
			}
		}
		return caps
	}
	return nil
}

func GenerateBuiltinTools(capabilities []string) []mcp.Tool {
	capSet := make(map[string]bool, len(capabilities))
	for _, c := range capabilities {
		capSet[c] = true
	}

	var tools []mcp.Tool

	if capSet[CapabilityCommands] {
		tools = append(tools,
			mcp.NewTool("sandbox_execute_command",
				mcp.WithDescription("Execute a shell command in the sandbox environment and return its output"),
				mcp.WithTitleAnnotation(SandboxBuiltinAnnotation),
				mcp.WithString("command", mcp.Required(), mcp.Description("The shell command to execute")),
				mcp.WithString("cwd", mcp.Description("Working directory for the command")),
			),
		)
	}

	if capSet[CapabilityFilesystem] {
		tools = append(tools,
			mcp.NewTool("sandbox_read_file",
				mcp.WithDescription("Read the content of a file in the sandbox"),
				mcp.WithTitleAnnotation(SandboxBuiltinAnnotation),
				mcp.WithReadOnlyHintAnnotation(true),
				mcp.WithString("path", mcp.Required(), mcp.Description("Absolute path of the file to read")),
			),
			mcp.NewTool("sandbox_read_file_bytes",
				mcp.WithDescription("Read a file in the sandbox and return its base64-encoded binary content"),
				mcp.WithTitleAnnotation(SandboxBuiltinAnnotation),
				mcp.WithReadOnlyHintAnnotation(true),
				mcp.WithString("path", mcp.Required(), mcp.Description("Absolute path of the file to read")),
			),
			mcp.NewTool("sandbox_write_file",
				mcp.WithDescription("Write content to a file in the sandbox (creates or overwrites)"),
				mcp.WithTitleAnnotation(SandboxBuiltinAnnotation),
				mcp.WithString("path", mcp.Required(), mcp.Description("Absolute path of the file to write")),
				mcp.WithString("content", mcp.Required(), mcp.Description("Content to write to the file")),
			),
			mcp.NewTool("sandbox_write_file_bytes",
				mcp.WithDescription("Write base64-encoded binary content to a file in the sandbox (creates or overwrites)"),
				mcp.WithTitleAnnotation(SandboxBuiltinAnnotation),
				mcp.WithString("path", mcp.Required(), mcp.Description("Absolute path of the file to write")),
				mcp.WithString("content_base64", mcp.Required(), mcp.Description("Base64-encoded binary content to write to the file")),
			),
			mcp.NewTool("sandbox_write_files",
				mcp.WithDescription("Write multiple files to the sandbox in a single request"),
				mcp.WithTitleAnnotation(SandboxBuiltinAnnotation),
				mcp.WithArray("entries",
					mcp.Required(),
					mcp.Description("Files to write. Each entry must include path and either content or content_base64."),
					mcp.Items(map[string]any{
						"type": "object",
						"properties": map[string]any{
							"path": map[string]any{
								"type":        "string",
								"description": "Absolute path of the file to write",
							},
							"content": map[string]any{
								"type":        "string",
								"description": "Text content to write to the file",
							},
							"content_base64": map[string]any{
								"type":        "string",
								"description": "Base64-encoded binary content to write to the file",
							},
						},
						"required": []string{"path"},
					}),
				),
			),
			mcp.NewTool("sandbox_list_dir",
				mcp.WithDescription("List files and directories at the given path in the sandbox"),
				mcp.WithTitleAnnotation(SandboxBuiltinAnnotation),
				mcp.WithReadOnlyHintAnnotation(true),
				mcp.WithString("path", mcp.Required(), mcp.Description("Directory path to list")),
				mcp.WithNumber("depth", mcp.Description("Depth of listing (default 1)")),
			),
			mcp.NewTool("sandbox_mkdir",
				mcp.WithDescription("Create a directory (and parent directories) in the sandbox"),
				mcp.WithTitleAnnotation(SandboxBuiltinAnnotation),
				mcp.WithString("path", mcp.Required(), mcp.Description("Directory path to create")),
			),
			mcp.NewTool("sandbox_remove",
				mcp.WithDescription("Remove a file or directory in the sandbox"),
				mcp.WithTitleAnnotation(SandboxBuiltinAnnotation),
				mcp.WithDestructiveHintAnnotation(true),
				mcp.WithString("path", mcp.Required(), mcp.Description("Path of the file or directory to remove")),
			),
			mcp.NewTool("sandbox_file_exists",
				mcp.WithDescription("Check if a file or directory exists in the sandbox"),
				mcp.WithTitleAnnotation(SandboxBuiltinAnnotation),
				mcp.WithReadOnlyHintAnnotation(true),
				mcp.WithString("path", mcp.Required(), mcp.Description("Path to check for existence")),
			),
		)
	}

	if capSet[CapabilityCodeInterpreter] {
		tools = append(tools,
			mcp.NewTool("sandbox_run_code",
				mcp.WithDescription("Execute code in a sandboxed code interpreter and return the result"),
				mcp.WithTitleAnnotation(SandboxBuiltinAnnotation),
				mcp.WithString("code", mcp.Required(), mcp.Description("Code to execute")),
				mcp.WithString("language", mcp.Required(),
					mcp.Description("Programming language"),
					mcp.Enum("python", "javascript", "typescript", "r")),
			),
		)
	}

	return tools
}

// sandboxEntry holds a dispatcher, builtin tool definitions, the accessible MCP URL,
// tunnel routing headers, and the MCP gateway token for an instance.
type sandboxEntry struct {
	sandbox       sandbox.Sandbox
	dispatcher    *SandboxToolDispatcher
	builtinTools  []mcp.Tool
	template      string
	mcpURL        string
	mcpToken      string
	servicePort   int
	tunnelHeaders map[string]string // X-Access-Token, X-Sandbox-ID
}

// SandboxRegistry manages sandbox instances for tool dispatching.
// It uses a local in-memory cache and falls back to SandboxStore + Connect() for lazy recovery.
type SandboxRegistry struct {
	mu               sync.RWMutex
	instances        map[string]*sandboxEntry
	store            SandboxStore
	connectionConfig sandbox.ConnectionConfig
	readinessProbe   SandboxReadinessProbe
	sandboxInfo      func(string, sandbox.ConnectionConfig) (*sandbox.SandboxInfo, error)
	now              func() time.Time
}

func NewSandboxRegistry(store SandboxStore, connConfig sandbox.ConnectionConfig) *SandboxRegistry {
	return &SandboxRegistry{
		instances:        make(map[string]*sandboxEntry),
		store:            store,
		connectionConfig: sandbox.FillDefaultConnectionConfig(connConfig),
		readinessProbe:   WaitForSandboxReadyWithPollInterval,
		sandboxInfo:      sandbox.GetSandboxInfo,
		now:              time.Now,
	}
}

func (r *SandboxRegistry) Register(sandboxID string, sb sandbox.Sandbox, capabilities []string, template, mcpURL string, servicePort int, tunnelHeaders map[string]string, mcpToken string) {
	baseHeaders := cloneHeaders(tunnelHeaders)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.instances[sandboxID] = &sandboxEntry{
		sandbox:       sb,
		dispatcher:    NewSandboxToolDispatcher(sb),
		builtinTools:  GenerateBuiltinTools(capabilities),
		template:      template,
		mcpURL:        mcpURL,
		mcpToken:      mcpToken,
		servicePort:   normalizeSandboxServicePort(servicePort),
		tunnelHeaders: baseHeaders,
	}
}

func (r *SandboxRegistry) Unregister(sandboxID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.instances, sandboxID)
}

// lazyLoad attempts to recover a sandbox entry from the store via Connect().
// Must be called WITHOUT holding any lock. Returns the entry or nil.
func (r *SandboxRegistry) lazyLoad(sandboxID string) *sandboxEntry {
	if r.store == nil {
		return nil
	}
	info, err := r.store.Get(context.Background(), sandboxID)
	if err != nil || info == nil {
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	connectTimeout := r.lazyConnectTimeoutSeconds(sandboxID)
	sb, err := sandbox.Connect(ctx, sandboxID, connectTimeout, r.connectionConfig)
	if err != nil {
		log.Warnf("lazy connect to sandbox %s failed, cleaning store: %v", sandboxID, err)
		_ = r.store.Delete(context.Background(), sandboxID)
		return nil
	}

	capabilities := GetCapabilitiesForTemplate(info.Template)
	mcpToken := ""
	if token, err := sb.GetMcpToken(ctx); err == nil {
		mcpToken = token
	}

	entry := &sandboxEntry{
		sandbox:       sb,
		dispatcher:    NewSandboxToolDispatcher(sb),
		builtinTools:  GenerateBuiltinTools(capabilities),
		template:      info.Template,
		mcpURL:        info.McpURL,
		mcpToken:      mcpToken,
		servicePort:   normalizeSandboxServicePort(info.ServicePort),
		tunnelHeaders: cloneHeaders(info.TunnelHeaders),
	}

	r.mu.Lock()
	if existing, ok := r.instances[sandboxID]; ok {
		r.mu.Unlock()
		return existing
	}
	r.instances[sandboxID] = entry
	r.mu.Unlock()

	log.Infof("lazy loaded sandbox %s from store (template=%s)", sandboxID, info.Template)
	return entry
}

func (r *SandboxRegistry) lazyConnectTimeoutSeconds(sandboxID string) int {
	if r.sandboxInfo == nil {
		return sandbox.DefaultSandboxTimeout
	}

	info, err := r.sandboxInfo(sandboxID, r.connectionConfig)
	if err != nil {
		log.Warnf("failed to get sandbox info for lazy connect %s, falling back to default timeout: %v", sandboxID, err)
		return sandbox.DefaultSandboxTimeout
	}
	if info == nil {
		return sandbox.DefaultSandboxTimeout
	}

	now := time.Now
	if r.now != nil {
		now = r.now
	}

	remaining := int(math.Ceil(info.EndAt.Sub(now()).Seconds()))
	if remaining < 1 {
		return 1
	}
	return remaining
}

func (r *SandboxRegistry) SetReadinessProbe(probe SandboxReadinessProbe) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if probe == nil {
		r.readinessProbe = WaitForSandboxReadyWithPollInterval
		return
	}
	r.readinessProbe = probe
}

func (r *SandboxRegistry) getEntry(sandboxID string) *sandboxEntry {
	r.mu.RLock()
	entry, ok := r.instances[sandboxID]
	r.mu.RUnlock()
	if ok {
		return entry
	}
	return r.lazyLoad(sandboxID)
}

func (r *SandboxRegistry) ProbeReady(ctx context.Context, sandboxID string, pollInterval time.Duration) error {
	entry := r.getEntry(sandboxID)
	if entry == nil {
		return fmt.Errorf("sandbox instance not found: %s", sandboxID)
	}

	r.mu.RLock()
	probe := r.readinessProbe
	r.mu.RUnlock()
	if probe == nil {
		probe = WaitForSandboxReadyWithPollInterval
	}

	return probe(ctx, entry.sandbox, pollInterval)
}

func (r *SandboxRegistry) Get(sandboxID string) *SandboxToolDispatcher {
	if entry := r.getEntry(sandboxID); entry != nil {
		return entry.dispatcher
	}
	return nil
}

func (r *SandboxRegistry) GetBuiltinTools(sandboxID string) []mcp.Tool {
	if entry := r.getEntry(sandboxID); entry != nil {
		return entry.builtinTools
	}
	return nil
}

func (r *SandboxRegistry) GetMcpURL(sandboxID string) string {
	if ctx := r.GetRouteContext(sandboxID); ctx != nil {
		return ctx.McpURL
	}
	return ""
}

func (r *SandboxRegistry) GetTunnelHeadersForPath(sandboxID string, path string) map[string]string {
	if ctx := r.GetRouteContext(sandboxID); ctx != nil {
		route, err := ctx.ResolvePath(path)
		if err == nil {
			return route.Headers
		}
	}
	return nil
}

func (r *SandboxRegistry) GetTunnelHeadersForCustomMCP(sandboxID string) map[string]string {
	if ctx := r.GetRouteContext(sandboxID); ctx != nil {
		route, err := ctx.ResolveRoute(SandboxRouteIntentCustomServiceMCP)
		if err == nil {
			return route.Headers
		}
	}
	return nil
}

func (r *SandboxRegistry) GetMcpToken(sandboxID string) string {
	if ctx := r.GetRouteContext(sandboxID); ctx != nil {
		return ctx.McpToken
	}
	return ""
}

func (r *SandboxRegistry) GetTemplate(sandboxID string) string {
	if ctx := r.GetRouteContext(sandboxID); ctx != nil {
		return ctx.Template
	}
	return ""
}

// GetSandbox returns the sandbox instance for the given ID, or nil if not found.
// It supports lazy loading from the shared SandboxStore.
func (r *SandboxRegistry) GetSandbox(sandboxID string) sandbox.Sandbox {
	if entry := r.getEntry(sandboxID); entry != nil {
		return entry.sandbox
	}
	return nil
}

func (r *SandboxRegistry) GetRouteContext(sandboxID string) *SandboxRouteContext {
	if entry := r.getEntry(sandboxID); entry != nil {
		return &SandboxRouteContext{
			SandboxID:     sandboxID,
			Template:      entry.template,
			McpURL:        entry.mcpURL,
			SecureBaseURL: normalizeSandboxRouteBaseURL(r.connectionConfig.TunnelSecureDomain),
			McpToken:      entry.mcpToken,
			ServicePort:   entry.servicePort,
			TunnelHeaders: cloneHeaders(entry.tunnelHeaders),
		}
	}
	return nil
}

func cloneHeaders(headers map[string]string) map[string]string {
	if len(headers) == 0 {
		return map[string]string{}
	}
	cloned := make(map[string]string, len(headers))
	for k, v := range headers {
		cloned[k] = v
	}
	return cloned
}

func normalizeSandboxServicePort(port int) int {
	if port <= 0 {
		return DefaultSandboxServicePort
	}
	return port
}

func isSandboxMCPPath(path string) bool {
	return path == "/mcp" || path == "/sse" || strings.HasPrefix(path, "/mcp/") || strings.HasPrefix(path, "/api/")
}

func (e *sandboxEntry) headersForPath(path string) map[string]string {
	headers := cloneHeaders(e.tunnelHeaders)
	port := e.servicePort
	if isSandboxMCPPath(path) {
		port = sandbox.McpPort
	}
	headers["X-Sandbox-Port"] = fmt.Sprintf("%d", port)
	return headers
}

func (e *sandboxEntry) headersForCustomMCP() map[string]string {
	headers := cloneHeaders(e.tunnelHeaders)
	headers["X-Sandbox-Port"] = fmt.Sprintf("%d", e.servicePort)
	return headers
}

// SandboxToolDispatcher routes call_tool requests to the sandbox SDK.
type SandboxToolDispatcher struct {
	sb sandbox.Sandbox
}

func NewSandboxToolDispatcher(sb sandbox.Sandbox) *SandboxToolDispatcher {
	return &SandboxToolDispatcher{sb: sb}
}

func (d *SandboxToolDispatcher) CallTool(ctx context.Context, name string, args map[string]interface{}) (*mcp.CallToolResult, error) {
	switch name {
	case "sandbox_execute_command":
		return d.executeCommand(ctx, args)
	case "sandbox_read_file":
		return d.readFile(ctx, args)
	case "sandbox_read_file_bytes":
		return d.readFileBytes(ctx, args)
	case "sandbox_write_file":
		return d.writeFile(ctx, args)
	case "sandbox_write_file_bytes":
		return d.writeFileBytes(ctx, args)
	case "sandbox_write_files":
		return d.writeFiles(ctx, args)
	case "sandbox_list_dir":
		return d.listDir(ctx, args)
	case "sandbox_mkdir":
		return d.makeDir(ctx, args)
	case "sandbox_remove":
		return d.remove(ctx, args)
	case "sandbox_file_exists":
		return d.fileExists(ctx, args)
	default:
		return nil, fmt.Errorf("unknown sandbox tool: %s", name)
	}
}

func (d *SandboxToolDispatcher) executeCommand(ctx context.Context, args map[string]interface{}) (*mcp.CallToolResult, error) {
	cmd, _ := args["command"].(string)
	if cmd == "" {
		return errorResult("command is required"), nil
	}
	cwd, _ := args["cwd"].(string)

	result, err := d.sb.Commands().Run(ctx, cmd, sandbox.CommandRunOpts{Cwd: cwd})
	if err != nil {
		return errorResult(fmt.Sprintf("failed to execute command: %v", err)), nil
	}

	output := result.Stdout
	if result.Stderr != "" {
		output += "\n[stderr]\n" + result.Stderr
	}
	if result.ExitCode != 0 {
		return &mcp.CallToolResult{
			Content: []mcp.Content{mcp.NewTextContent(fmt.Sprintf("exit_code: %d\n%s", result.ExitCode, output))},
			IsError: true,
		}, nil
	}
	return textResult(output), nil
}

func (d *SandboxToolDispatcher) readFile(ctx context.Context, args map[string]interface{}) (*mcp.CallToolResult, error) {
	path, _ := args["path"].(string)
	if path == "" {
		return errorResult("path is required"), nil
	}

	content, err := d.sb.Files().ReadText(ctx, path, "")
	if err != nil {
		return errorResult(fmt.Sprintf("failed to read file: %v", err)), nil
	}
	return textResult(content), nil
}

func (d *SandboxToolDispatcher) readFileBytes(ctx context.Context, args map[string]interface{}) (*mcp.CallToolResult, error) {
	path, _ := args["path"].(string)
	if path == "" {
		return errorResult("path is required"), nil
	}

	content, err := d.sb.Files().Read(ctx, path, "")
	if err != nil {
		return errorResult(fmt.Sprintf("failed to read file: %v", err)), nil
	}
	payload, _ := json.Marshal(map[string]interface{}{
		"path":           path,
		"content_base64": base64.StdEncoding.EncodeToString(content),
		"size_bytes":     len(content),
	})
	return textResult(string(payload)), nil
}

func (d *SandboxToolDispatcher) writeFile(ctx context.Context, args map[string]interface{}) (*mcp.CallToolResult, error) {
	path, _ := args["path"].(string)
	content, _ := args["content"].(string)
	if path == "" {
		return errorResult("path is required"), nil
	}

	info, err := d.sb.Files().Write(ctx, path, []byte(content), "")
	if err != nil {
		return errorResult(fmt.Sprintf("failed to write file: %v", err)), nil
	}
	data, _ := json.Marshal(info)
	return textResult(string(data)), nil
}

type sandboxWriteFileEntry struct {
	Path          string  `json:"path"`
	Content       *string `json:"content,omitempty"`
	ContentBase64 *string `json:"content_base64,omitempty"`
}

func (d *SandboxToolDispatcher) writeFileBytes(ctx context.Context, args map[string]interface{}) (*mcp.CallToolResult, error) {
	path, _ := args["path"].(string)
	contentBase64, _ := args["content_base64"].(string)
	_, hasContentBase64 := args["content_base64"]
	if path == "" {
		return errorResult("path is required"), nil
	}
	if !hasContentBase64 {
		return errorResult("content_base64 is required"), nil
	}

	decoded, err := base64.StdEncoding.DecodeString(contentBase64)
	if err != nil {
		return errorResult(fmt.Sprintf("failed to decode content_base64: %v", err)), nil
	}

	info, err := d.sb.Files().Write(ctx, path, decoded, "")
	if err != nil {
		return errorResult(fmt.Sprintf("failed to write file: %v", err)), nil
	}
	data, _ := json.Marshal(info)
	return textResult(string(data)), nil
}

func (d *SandboxToolDispatcher) writeFiles(ctx context.Context, args map[string]interface{}) (*mcp.CallToolResult, error) {
	rawEntries, ok := args["entries"]
	if !ok {
		return errorResult("entries is required"), nil
	}

	entryBytes, err := json.Marshal(rawEntries)
	if err != nil {
		return errorResult(fmt.Sprintf("failed to parse entries: %v", err)), nil
	}

	var entries []sandboxWriteFileEntry
	if err := json.Unmarshal(entryBytes, &entries); err != nil {
		return errorResult(fmt.Sprintf("failed to parse entries: %v", err)), nil
	}
	if len(entries) == 0 {
		return errorResult("entries must not be empty"), nil
	}

	files := make([]sandbox.WriteEntry, 0, len(entries))
	for idx, entry := range entries {
		if entry.Path == "" {
			return errorResult(fmt.Sprintf("entries[%d].path is required", idx)), nil
		}

		hasText := entry.Content != nil
		hasBinary := entry.ContentBase64 != nil
		if hasText == hasBinary {
			return errorResult(fmt.Sprintf("entries[%d] must provide exactly one of content or content_base64", idx)), nil
		}

		var data []byte
		if hasText {
			data = []byte(*entry.Content)
		} else {
			decoded, err := base64.StdEncoding.DecodeString(*entry.ContentBase64)
			if err != nil {
				return errorResult(fmt.Sprintf("failed to decode entries[%d].content_base64: %v", idx, err)), nil
			}
			data = decoded
		}

		files = append(files, sandbox.WriteEntry{
			Path: entry.Path,
			Data: data,
		})
	}

	results, err := d.sb.Files().WriteFiles(ctx, files, "")
	if err != nil {
		return errorResult(fmt.Sprintf("failed to write files: %v", err)), nil
	}
	data, _ := json.Marshal(results)
	return textResult(string(data)), nil
}

func (d *SandboxToolDispatcher) listDir(ctx context.Context, args map[string]interface{}) (*mcp.CallToolResult, error) {
	path, _ := args["path"].(string)
	if path == "" {
		return errorResult("path is required"), nil
	}
	depth := uint32(1)
	if d, ok := args["depth"].(float64); ok && d > 0 {
		depth = uint32(d)
	}

	entries, err := d.sb.Files().List(ctx, path, depth, "")
	if err != nil {
		return errorResult(fmt.Sprintf("failed to list directory: %v", err)), nil
	}
	data, _ := json.Marshal(entries)
	return textResult(string(data)), nil
}

func (d *SandboxToolDispatcher) makeDir(ctx context.Context, args map[string]interface{}) (*mcp.CallToolResult, error) {
	path, _ := args["path"].(string)
	if path == "" {
		return errorResult("path is required"), nil
	}

	created, err := d.sb.Files().MakeDir(ctx, path, "")
	if err != nil {
		return errorResult(fmt.Sprintf("failed to create directory: %v", err)), nil
	}
	if created {
		return textResult("directory created: " + path), nil
	}
	return textResult("directory already exists: " + path), nil
}

func (d *SandboxToolDispatcher) remove(ctx context.Context, args map[string]interface{}) (*mcp.CallToolResult, error) {
	path, _ := args["path"].(string)
	if path == "" {
		return errorResult("path is required"), nil
	}

	err := d.sb.Files().Remove(ctx, path, "")
	if err != nil {
		return errorResult(fmt.Sprintf("failed to remove: %v", err)), nil
	}
	return textResult("removed: " + path), nil
}

func (d *SandboxToolDispatcher) fileExists(ctx context.Context, args map[string]interface{}) (*mcp.CallToolResult, error) {
	path, _ := args["path"].(string)
	if path == "" {
		return errorResult("path is required"), nil
	}

	exists, err := d.sb.Files().Exists(ctx, path, "")
	if err != nil {
		return errorResult(fmt.Sprintf("failed to check existence: %v", err)), nil
	}
	data, _ := json.Marshal(map[string]interface{}{"path": path, "exists": exists})
	return textResult(string(data)), nil
}

func textResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{mcp.NewTextContent(text)},
	}
}

func errorResult(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{mcp.NewTextContent(msg)},
		IsError: true,
	}
}
