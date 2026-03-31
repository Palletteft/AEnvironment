/*
Copyright 2025.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"api-service/constants"
	"api-service/service"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// MCP gateway constant definitions
const (
	HeaderContentType  = "Content-Type"
	HeaderCacheControl = "Cache-Control"
	HeaderConnection   = "Connection"
	HeaderAccept       = "Accept"

	ContentTypeSSE  = "text/event-stream"
	ContentTypeJSON = "application/json"

	PathHealth = "/health"
	PathSSE    = "/sse"

	MethodGET  = "GET"
	MethodPOST = "POST"
)

// MCPGateway MCP gateway struct
type MCPGateway struct {
	router          *gin.RouterGroup
	sandboxRegistry *service.SandboxRegistry
}

// NewMCPGateway creates a new MCP gateway instance.
// sandboxRegistry may be nil if not running in sandbox mode.
func NewMCPGateway(router *gin.RouterGroup, sandboxRegistry *service.SandboxRegistry) *MCPGateway {
	gateway := &MCPGateway{
		router:          router,
		sandboxRegistry: sandboxRegistry,
	}

	gateway.setupRoutes()
	return gateway
}

func (g *MCPGateway) setupRoutes() {
	g.router.Any("/*path", g.innerRouter)
}

func (g *MCPGateway) innerRouter(c *gin.Context) {
	proxyURL, _ := g.getMCPSeverURL(c)
	path := c.Param("path")

	// Determine once whether this instance is a sandbox to avoid repeated
	// registry lookups (each getEntry call may hit Redis for non-sandbox IDs).
	isSandbox := false
	if g.sandboxRegistry != nil {
		instanceID := c.GetHeader(constants.HeaderEnvInstanceID)
		if registeredURL := g.sandboxRegistry.GetMcpURL(instanceID); registeredURL != "" {
			proxyURL = registeredURL
			c.Request.Header.Set(constants.HeaderMCPServerURL, proxyURL)
			isSandbox = true
		}
		if isSandbox {
			if tunnelHeaders := g.sandboxRegistry.GetTunnelHeadersForPath(instanceID, path); tunnelHeaders != nil {
				for k, v := range tunnelHeaders {
					c.Request.Header.Set(k, v)
				}
			}
		}
	}

	if path == PathHealth {
		if isSandbox {
			// Templates without an internal MCP server (e.g. "base") have no
			// /health endpoint. Return healthy directly for sandbox instances.
			c.JSON(http.StatusOK, gin.H{
				"success": true,
				"data": gin.H{
					"status":  "healthy",
					"message": "sandbox instance is running",
				},
			})
			return
		}
		g.healthCheck(c)
		return
	}

	if proxyURL != "" {
		// Only intercept MCP protocol messages for sandbox instances.
		// Non-sandbox backends (local, k8s, standard, faas) must have all
		// MCP traffic proxied transparently so the container handles the
		// full session lifecycle (initialize → tools/list → tools/call).
		if isSandbox && path != PathSSE && c.Request.Method == MethodPOST {
			if handled := g.tryHandleSandboxMCPRequest(c, proxyURL); handled {
				return
			}
		}

		switch path {
		case PathSSE:
			g.handleMCPSSEWithHeader(c)
			return
		default:
			g.handleMCPHTTPWithHeader(c)
		}
	}
}

// tryHandleSandboxMCPRequest peeks at the JSON-RPC body to handle MCP protocol
// for sandbox instances at the gateway level:
//   - initialize: return server capabilities directly
//   - notifications/initialized: acknowledge
//   - tools/list: return builtin tools (merged with custom tools if available)
//   - tools/call: dispatch sandbox_ tools via SDK, proxy others
//   - ping: respond with empty result
func (g *MCPGateway) tryHandleSandboxMCPRequest(c *gin.Context, proxyURL string) bool {
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		return false
	}
	c.Request.Body = io.NopCloser(bytes.NewBuffer(body))

	var rpcReq struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
	}
	if json.Unmarshal(body, &rpcReq) != nil {
		return false
	}

	switch rpcReq.Method {
	case "initialize":
		return g.handleSandboxInitialize(c, rpcReq.ID)
	case "notifications/initialized":
		c.Status(http.StatusOK)
		return true
	case "tools/list":
		return g.handleSandboxToolList(c, proxyURL, body, rpcReq.ID)
	case "tools/call":
		return g.handleSandboxToolCall(c, proxyURL, rpcReq.ID, body, rpcReq.Params)
	case "ping":
		g.respondJSONRPC(c, rpcReq.ID, map[string]interface{}{})
		return true
	default:
		return false
	}
}

// handleSandboxInitialize returns MCP server capabilities directly without proxying.
func (g *MCPGateway) handleSandboxInitialize(c *gin.Context, rpcID json.RawMessage) bool {
	g.respondJSONRPC(c, rpcID, map[string]interface{}{
		"protocolVersion": "2025-03-26",
		"capabilities": map[string]interface{}{
			"tools": map[string]interface{}{},
		},
		"serverInfo": map[string]interface{}{
			"name":    "aenv-sandbox-gateway",
			"version": "1.0.0",
		},
	})
	return true
}

// handleSandboxToolList proxies tools/list to the instance, then merges sandbox builtin tools.
func (g *MCPGateway) handleSandboxToolList(c *gin.Context, proxyURL string, reqBody []byte, rpcID json.RawMessage) bool {
	instanceID := c.GetHeader(constants.HeaderEnvInstanceID)
	builtinTools := g.sandboxRegistry.GetBuiltinTools(instanceID)
	if builtinTools == nil {
		return false
	}

	customToolsRaw := g.proxyToolsList(c, proxyURL, reqBody, instanceID)

	builtinToolsRaw := make([]json.RawMessage, 0, len(builtinTools))
	for _, t := range builtinTools {
		if data, err := json.Marshal(t); err == nil {
			builtinToolsRaw = append(builtinToolsRaw, data)
		}
	}

	allTools := append(customToolsRaw, builtinToolsRaw...)

	g.respondJSONRPC(c, rpcID, map[string]interface{}{
		"tools": allTools,
	})
	return true
}

// proxyToolsList establishes a full MCP session with the sandbox gateway
// (initialize → notifications/initialized → tools/list) and returns custom tools.
func (g *MCPGateway) proxyToolsList(c *gin.Context, proxyURL string, _ []byte, instanceID string) []json.RawMessage {
	session := &sandboxMCPSession{
		url:        proxyURL,
		instanceID: instanceID,
		mcpToken:   g.sandboxRegistry.GetMcpToken(instanceID),
		client:     &http.Client{Timeout: 15 * time.Second},
	}
	headers := g.sandboxRegistry.GetTunnelHeadersForCustomMCP(instanceID)
	if g.sandboxRegistry.GetTemplate(instanceID) == "mcp-gateway" {
		headers = g.sandboxRegistry.GetTunnelHeadersForPath(instanceID, "/mcp")
	}
	for k, v := range headers {
		session.tunnelHeaders = append(session.tunnelHeaders, [2]string{k, v})
	}

	ctx := c.Request.Context()

	// Step 1: initialize
	initBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"aenv-gateway-proxy","version":"1.0.0"}}}`
	if _, err := session.send(ctx, initBody); err != nil {
		log.Printf("[sandbox-proxy] tools/list: initialize failed for %s: %v", instanceID, err)
		return nil
	}

	// Step 2: notifications/initialized
	notifBody := `{"jsonrpc":"2.0","method":"notifications/initialized"}`
	if _, err := session.send(ctx, notifBody); err != nil {
		log.Printf("[sandbox-proxy] tools/list: notifications/initialized failed for %s: %v", instanceID, err)
	}

	// Step 3: tools/list
	toolsBody := `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`
	data, err := session.send(ctx, toolsBody)
	if err != nil {
		log.Printf("[sandbox-proxy] tools/list: request failed for %s: %v", instanceID, err)
		return nil
	}

	var rpcResp struct {
		Result struct {
			Tools []json.RawMessage `json:"tools"`
		} `json:"result"`
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(data, &rpcResp); err != nil {
		log.Printf("[sandbox-proxy] tools/list: failed to parse response for %s: %v (body=%s)", instanceID, err, truncate(string(data), 500))
		return nil
	}
	if rpcResp.Error != nil {
		log.Printf("[sandbox-proxy] tools/list: RPC error for %s: [%d] %s", instanceID, rpcResp.Error.Code, rpcResp.Error.Message)
		return nil
	}

	log.Printf("[sandbox-proxy] tools/list: got %d custom tools from %s", len(rpcResp.Result.Tools), instanceID)
	return rpcResp.Result.Tools
}

// sandboxMCPSession holds state for a short-lived MCP session with a sandbox gateway.
type sandboxMCPSession struct {
	url           string
	instanceID    string
	mcpToken      string
	sessionID     string
	tunnelHeaders [][2]string
	client        *http.Client
}

// send sends a JSON-RPC request and returns the parsed JSON-RPC response body.
// It handles SSE responses and manages the Mcp-Session-Id header.
func (s *sandboxMCPSession) send(ctx context.Context, body string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "POST", s.url, strings.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}

	req.Header.Set(HeaderContentType, ContentTypeJSON)
	req.Header.Set(HeaderAccept, "application/json, text/event-stream")
	for _, h := range s.tunnelHeaders {
		req.Header.Set(h[0], h[1])
	}
	if s.mcpToken != "" {
		req.Header.Set("Authorization", "Bearer "+s.mcpToken)
	}
	if s.sessionID != "" {
		req.Header.Set("Mcp-Session-Id", s.sessionID)
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http request: %w", err)
	}
	defer resp.Body.Close()

	// Capture session ID
	if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
		s.sessionID = sid
	}

	if resp.StatusCode == http.StatusAccepted {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(string(respBody), 500))
	}

	respBody, _ := io.ReadAll(resp.Body)
	contentType := resp.Header.Get(HeaderContentType)

	// Extract JSON-RPC from SSE if needed
	if strings.Contains(contentType, ContentTypeSSE) {
		if data := extractSSEData(respBody); data != nil {
			return data, nil
		}
		return nil, fmt.Errorf("no JSON-RPC data in SSE response")
	}

	return respBody, nil
}

// extractSSEData finds the first "data:" line in SSE body containing a JSON-RPC response.
func extractSSEData(body []byte) []byte {
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "data:") {
			data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if len(data) > 0 && data[0] == '{' {
				return []byte(data)
			}
		}
	}
	return nil
}

// handleSandboxToolCall dispatches sandbox_ prefixed tools via the SDK.
// Non-builtin tools are proxied to the sandbox's internal MCP gateway.
func (g *MCPGateway) handleSandboxToolCall(c *gin.Context, proxyURL string, rpcID json.RawMessage, reqBody []byte, params json.RawMessage) bool {
	var callParams struct {
		Name      string                 `json:"name"`
		Arguments map[string]interface{} `json:"arguments"`
	}
	if json.Unmarshal(params, &callParams) != nil {
		return false
	}

	instanceID := c.GetHeader(constants.HeaderEnvInstanceID)
	if instanceID == "" {
		g.respondJSONRPC(c, rpcID, map[string]interface{}{
			"content": []map[string]interface{}{
				{"type": "text", "text": "missing " + constants.HeaderEnvInstanceID + " header"},
			},
			"isError": true,
		})
		return true
	}

	// Builtin sandbox_ tools: dispatch via SDK
	if service.IsSandboxBuiltinTool(callParams.Name) {
		return g.dispatchBuiltinToolCall(c, instanceID, callParams.Name, callParams.Arguments, rpcID)
	}

	// Custom tools: proxy to the sandbox's internal MCP gateway
	log.Printf("[sandbox-proxy] tools/call: proxying custom tool %q to %s (instance=%s)", callParams.Name, proxyURL, instanceID)
	return g.proxyToolCall(c, proxyURL, reqBody, instanceID, rpcID)
}

// dispatchBuiltinToolCall handles sandbox_ prefixed tools via the SDK dispatcher.
func (g *MCPGateway) dispatchBuiltinToolCall(c *gin.Context, instanceID, toolName string, args map[string]interface{}, rpcID json.RawMessage) bool {
	dispatcher := g.sandboxRegistry.Get(instanceID)
	if dispatcher == nil {
		g.respondJSONRPC(c, rpcID, map[string]interface{}{
			"content": []map[string]interface{}{
				{"type": "text", "text": "sandbox instance not found: " + instanceID},
			},
			"isError": true,
		})
		return true
	}

	result, err := dispatcher.CallTool(c.Request.Context(), toolName, args)
	if err != nil {
		g.respondJSONRPC(c, rpcID, map[string]interface{}{
			"content": []map[string]interface{}{
				{"type": "text", "text": "sandbox tool error: " + err.Error()},
			},
			"isError": true,
		})
		return true
	}

	g.respondJSONRPC(c, rpcID, result)
	return true
}

// proxyToolCall establishes a full MCP session, then forwards tools/call to the sandbox gateway.
func (g *MCPGateway) proxyToolCall(c *gin.Context, proxyURL string, reqBody []byte, instanceID string, rpcID json.RawMessage) bool {
	session := &sandboxMCPSession{
		url:        proxyURL,
		instanceID: instanceID,
		mcpToken:   g.sandboxRegistry.GetMcpToken(instanceID),
		client:     &http.Client{Timeout: 60 * time.Second},
	}
	headers := g.sandboxRegistry.GetTunnelHeadersForCustomMCP(instanceID)
	if g.sandboxRegistry.GetTemplate(instanceID) == "mcp-gateway" {
		headers = g.sandboxRegistry.GetTunnelHeadersForPath(instanceID, "/mcp")
	}
	for k, v := range headers {
		session.tunnelHeaders = append(session.tunnelHeaders, [2]string{k, v})
	}

	ctx := c.Request.Context()

	// Initialize session
	initBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"aenv-gateway-proxy","version":"1.0.0"}}}`
	if _, err := session.send(ctx, initBody); err != nil {
		log.Printf("[sandbox-proxy] tools/call: initialize failed for %s: %v", instanceID, err)
		g.respondJSONRPC(c, rpcID, map[string]interface{}{
			"content": []map[string]interface{}{
				{"type": "text", "text": "MCP session init failed: " + err.Error()},
			},
			"isError": true,
		})
		return true
	}
	notifBody := `{"jsonrpc":"2.0","method":"notifications/initialized"}`
	session.send(ctx, notifBody)

	// Forward the original tools/call request
	data, err := session.send(ctx, string(reqBody))
	if err != nil {
		log.Printf("[sandbox-proxy] tools/call: request failed for %s: %v", instanceID, err)
		g.respondJSONRPC(c, rpcID, map[string]interface{}{
			"content": []map[string]interface{}{
				{"type": "text", "text": "proxy request failed: " + err.Error()},
			},
			"isError": true,
		})
		return true
	}

	c.Data(http.StatusOK, ContentTypeJSON, data)
	return true
}

// respondJSONRPC writes a JSON-RPC 2.0 response.
func (g *MCPGateway) respondJSONRPC(c *gin.Context, id json.RawMessage, result interface{}) {
	c.JSON(http.StatusOK, map[string]interface{}{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  result,
	})
}

func (g *MCPGateway) healthCheck(c *gin.Context) {
	proxyURL := c.GetHeader(constants.HeaderMCPServerURL)
	if proxyURL == "" {
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"data": gin.H{
				"status":  "healthy",
				"message": "MCP Gateway is running",
			},
		})
		return
	}

	// Proxy health check to the target instance to verify it's actually reachable
	parsed, err := url.Parse(proxyURL)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{
			"success": false,
			"error":   "invalid proxy URL: " + err.Error(),
		})
		return
	}

	targetHealthURL := *parsed
	targetHealthURL.Path = "/health"

	client := &http.Client{Timeout: 3 * time.Second}
	req, err := http.NewRequestWithContext(c.Request.Context(), "GET", targetHealthURL.String(), nil)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{
			"success": false,
			"error":   "failed to create health request: " + err.Error(),
		})
		return
	}
	// Forward tunnel routing headers so the request reaches the correct sandbox
	for _, h := range []string{"X-Access-Token", "X-Sandbox-ID", "X-Sandbox-Port"} {
		if v := c.GetHeader(h); v != "" {
			req.Header.Set(h, v)
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{
			"success": false,
			"error":   "instance not reachable: " + err.Error(),
		})
		return
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != http.StatusOK {
		c.JSON(http.StatusBadGateway, gin.H{
			"success": false,
			"error":   "instance health check returned " + resp.Status,
		})
		return
	}

	var result map[string]interface{}
	if json.Unmarshal(body, &result) == nil {
		if _, ok := result["success"]; ok {
			c.JSON(http.StatusOK, result)
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"data":    result,
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"status":  "healthy",
			"message": string(body),
		},
	})
}

func (g *MCPGateway) getMCPSeverURL(c *gin.Context) (string, error) {
	mcpServerURL := c.GetHeader(constants.HeaderMCPServerURL)
	if mcpServerURL == "" {
		return "", &MCPError{
			Code:    http.StatusBadRequest,
			Message: constants.HeaderMCPServerURL + " header is required",
		}
	}
	return mcpServerURL, nil
}

func (g *MCPGateway) validateAndParseURL(rawURL string) (*url.URL, error) {
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return nil, &MCPError{
			Code:    http.StatusBadRequest,
			Message: "Invalid MCP server URL format",
			Details: err.Error(),
		}
	}
	return parsedURL, nil
}

func (g *MCPGateway) buildTargetURL(serverURL *url.URL, path string, rawQuery string) url.URL {
	targetURL := *serverURL
	targetURL.Path = path
	if targetURL.Path == "" {
		targetURL.Path = "/"
	}
	targetURL.RawQuery = rawQuery
	return targetURL
}

func (g *MCPGateway) copyHeadersExcept(source http.Header, target http.Header, excludeHeaders ...string) {
	excludeMap := make(map[string]bool)
	for _, header := range excludeHeaders {
		excludeMap[header] = true
	}

	for name, values := range source {
		if excludeMap[name] {
			continue
		}
		for _, value := range values {
			target.Add(name, value)
		}
	}
}

func (g *MCPGateway) handleMCPSSEWithHeader(c *gin.Context) {
	mcpServerURL, err := g.getMCPSeverURL(c)
	if err != nil {
		if mcpErr, ok := err.(*MCPError); ok {
			c.JSON(mcpErr.Code, gin.H{"error": mcpErr.Message})
		} else {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		}
		return
	}

	serverURL, err := g.validateAndParseURL(mcpServerURL)
	if err != nil {
		if mcpErr, ok := err.(*MCPError); ok {
			c.JSON(mcpErr.Code, gin.H{"error": mcpErr.Message})
		} else {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		}
		return
	}

	c.Header(HeaderContentType, ContentTypeSSE)
	c.Header(HeaderCacheControl, "no-cache")
	c.Header(HeaderConnection, "keep-alive")
	c.Header("Access-Control-Allow-Origin", "*")

	targetURL := g.buildTargetURL(serverURL, c.Request.URL.Path, c.Request.URL.RawQuery)

	req, err := http.NewRequest(MethodGET, targetURL.String(), nil)
	if err != nil {
		log.Printf("Failed to create request: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create request"})
		return
	}

	req.Header.Set(HeaderAccept, ContentTypeSSE)
	req.Header.Set(HeaderCacheControl, "no-cache")

	g.copyHeadersExcept(c.Request.Header, req.Header, constants.HeaderMCPServerURL)

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		log.Printf("Failed to connect to MCP server (%s): %v", mcpServerURL, err)
		c.JSON(http.StatusBadGateway, gin.H{"error": "Failed to connect to MCP server"})
		return
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			log.Printf("failed to close response body: %v", closeErr)
		}
	}()

	if resp.StatusCode != http.StatusOK {
		log.Printf("MCP server (%s) returned status: %d", mcpServerURL, resp.StatusCode)
		c.JSON(resp.StatusCode, gin.H{"error": "MCP server error"})
		return
	}

	for name, values := range resp.Header {
		if name != HeaderContentType {
			for _, value := range values {
				c.Header(name, value)
			}
		}
	}

	c.Header(HeaderContentType, ContentTypeSSE)

	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		if err != nil {
			if err != io.EOF {
				log.Printf("Error reading from MCP server (%s): %v", mcpServerURL, err)
			}
			break
		}

		if n > 0 {
			_, writeErr := c.Writer.Write(buf[:n])
			if writeErr != nil {
				log.Printf("Error writing to client: %v", writeErr)
				break
			}

			if flusher, ok := c.Writer.(http.Flusher); ok {
				flusher.Flush()
			}
		}
	}
}

func (g *MCPGateway) handleMCPHTTPWithHeader(c *gin.Context) {
	mcpServerURL, err := g.getMCPSeverURL(c)
	if err != nil {
		if mcpErr, ok := err.(*MCPError); ok {
			c.JSON(mcpErr.Code, gin.H{"error": mcpErr.Message})
		} else {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		}
		return
	}

	serverURL, err := g.validateAndParseURL(mcpServerURL)
	if err != nil {
		if mcpErr, ok := err.(*MCPError); ok {
			c.JSON(mcpErr.Code, gin.H{"error": mcpErr.Message})
		} else {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		}
		return
	}

	targetURL := g.buildTargetURL(serverURL, "", "")

	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(&targetURL)
			pr.Out.Header.Del(constants.HeaderMCPServerURL)
		},
	}

	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		log.Printf("Proxy error for server %s: %v", mcpServerURL, err)
		c.JSON(http.StatusBadGateway, gin.H{
			"error":   "Failed to forward request to MCP server",
			"details": err.Error(),
			"server":  mcpServerURL,
		})
	}

	proxy.ServeHTTP(c.Writer, c.Request)
}

func (g *MCPGateway) GetRouter() *gin.RouterGroup {
	return g.router
}

// MCPError custom MCP error type
type MCPError struct {
	Code    int
	Message string
	Details string
}

func (e *MCPError) Error() string {
	if e.Details != "" {
		return e.Message + ": " + e.Details
	}
	return e.Message
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}
