package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/mark3labs/mcp-go/mcp"
)

const sandboxMCPProtocolVersion = "2024-11-05"

type SandboxMCPClient struct {
	route     *SandboxResolvedRoute
	client    *http.Client
	sessionID string
}

func NewSandboxMCPClient(route *SandboxResolvedRoute, httpClient *http.Client) *SandboxMCPClient {
	if httpClient == nil {
		httpClient = &http.Client{}
	}
	return &SandboxMCPClient{
		route:  route,
		client: httpClient,
	}
}

func (c *SandboxMCPClient) Initialize(ctx context.Context, clientName string) error {
	body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"%s","capabilities":{},"clientInfo":{"name":"%s","version":"1.0.0"}}}`, sandboxMCPProtocolVersion, clientName)
	_, err := c.Send(ctx, body)
	return err
}

func (c *SandboxMCPClient) NotifyInitialized(ctx context.Context) error {
	_, err := c.Send(ctx, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	return err
}

func (c *SandboxMCPClient) ListTools(ctx context.Context) ([]mcp.Tool, error) {
	data, err := c.Send(ctx, `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`)
	if err != nil {
		return nil, fmt.Errorf("tools/list: %w", err)
	}

	var rpcResp struct {
		Result struct {
			Tools []mcp.Tool `json:"tools"`
		} `json:"result"`
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(data, &rpcResp); err != nil {
		return nil, fmt.Errorf("parse tools/list response: %w", err)
	}
	if rpcResp.Error != nil {
		return nil, fmt.Errorf("rpc error [%d]: %s", rpcResp.Error.Code, rpcResp.Error.Message)
	}

	return rpcResp.Result.Tools, nil
}

func (c *SandboxMCPClient) ListToolsRaw(ctx context.Context) ([]json.RawMessage, error) {
	data, err := c.Send(ctx, `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`)
	if err != nil {
		return nil, fmt.Errorf("tools/list: %w", err)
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
		return nil, fmt.Errorf("parse tools/list response: %w", err)
	}
	if rpcResp.Error != nil {
		return nil, fmt.Errorf("rpc error [%d]: %s", rpcResp.Error.Code, rpcResp.Error.Message)
	}

	return rpcResp.Result.Tools, nil
}

func (c *SandboxMCPClient) Send(ctx context.Context, body string) ([]byte, error) {
	if c.route == nil {
		return nil, fmt.Errorf("sandbox route is nil")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.route.URL, bytes.NewReader([]byte(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if c.sessionID != "" {
		req.Header.Set("Mcp-Session-Id", c.sessionID)
	}
	for k, v := range c.route.Headers {
		req.Header.Set(k, v)
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
		c.sessionID = sid
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusAccepted {
		return nil, fmt.Errorf("http %d: %s", resp.StatusCode, truncateBody(data))
	}

	return extractMCPResponseData(data, resp.Header.Get("Content-Type")), nil
}

func extractMCPResponseData(data []byte, contentType string) []byte {
	if contentType != "text/event-stream" && contentType != "text/event-stream; charset=utf-8" {
		return data
	}
	for _, line := range bytes.Split(data, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if bytes.HasPrefix(line, []byte("data:")) {
			return bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
		}
	}
	return data
}
