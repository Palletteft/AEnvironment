package controller

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"api-service/service"
)

const (
	envdStreamingContentType   = "application/connect+json"
	envdProtocolVersion        = "1"
	envdEndStreamEnvelopeFlag  = 0b00000010
	envdCompressedEnvelopeFlag = 0b00000001
	envdKeepalivePingHeader    = "Keepalive-Ping-Interval"
	envdKeepaliveIntervalSec   = 10
)

var envdStreamHTTPClient = &http.Client{}

type envdProcessSelector struct {
	PID *uint32 `json:"pid,omitempty"`
	Tag *string `json:"tag,omitempty"`
}

type envdPTYSize struct {
	Cols uint32 `json:"cols,omitempty"`
	Rows uint32 `json:"rows,omitempty"`
}

type envdPTY struct {
	Size *envdPTYSize `json:"size,omitempty"`
}

type envdProcessConfig struct {
	Cmd  string            `json:"cmd"`
	Args []string          `json:"args,omitempty"`
	Envs map[string]string `json:"envs,omitempty"`
	Cwd  *string           `json:"cwd,omitempty"`
}

type envdStartRequest struct {
	Process *envdProcessConfig `json:"process,omitempty"`
	PTY     *envdPTY           `json:"pty,omitempty"`
	Tag     *string            `json:"tag,omitempty"`
	Stdin   *bool              `json:"stdin,omitempty"`
}

type envdConnectRequest struct {
	Process *envdProcessSelector `json:"process,omitempty"`
}

type envdStreamMessage struct {
	Event *envdProcessEvent `json:"event,omitempty"`
}

type envdProcessEvent struct {
	Start     *envdStartEvent     `json:"start,omitempty"`
	Data      *envdDataEvent      `json:"data,omitempty"`
	End       *envdEndEvent       `json:"end,omitempty"`
	Keepalive *envdKeepAliveEvent `json:"keepalive,omitempty"`
}

type envdStartEvent struct {
	PID uint32 `json:"pid,omitempty"`
}

type envdDataEvent struct {
	Stdout []byte `json:"stdout,omitempty"`
	Stderr []byte `json:"stderr,omitempty"`
	Pty    []byte `json:"pty,omitempty"`
}

type envdEndEvent struct {
	ExitCode int32   `json:"exitCode,omitempty"`
	Exited   bool    `json:"exited,omitempty"`
	Status   string  `json:"status,omitempty"`
	Error    *string `json:"error,omitempty"`
}

type envdKeepAliveEvent struct{}

type envdEndStreamMessage struct {
	Error   *envdWireError `json:"error,omitempty"`
	Trailer http.Header    `json:"metadata,omitempty"`
}

type envdWireError struct {
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
}

type envdPtyStream struct {
	resp *http.Response
}

type envdPtyResult struct {
	ExitCode int32
	Error    string
}

func (e *envdWireError) toError() error {
	if e == nil {
		return nil
	}
	if e.Code != "" && e.Message != "" {
		return fmt.Errorf("%s: %s", strings.ToLower(e.Code), e.Message)
	}
	if e.Message != "" {
		return fmt.Errorf("%s", e.Message)
	}
	if e.Code != "" {
		return fmt.Errorf("%s", strings.ToLower(e.Code))
	}
	return fmt.Errorf("envd stream ended with an unknown error")
}

func (s *envdPtyStream) close() {
	if s == nil || s.resp == nil || s.resp.Body == nil {
		return
	}
	_ = s.resp.Body.Close()
}

func envdAuthHeader(user string) string {
	if user == "" {
		return ""
	}
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"))
}

func envdDefaultShellEnvs() map[string]string {
	return map[string]string{
		"TERM":   "xterm-256color",
		"LANG":   "C.UTF-8",
		"LC_ALL": "C.UTF-8",
	}
}

func envdEnvelopeJSON(v any) ([]byte, error) {
	payload, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	envelope := make([]byte, 5+len(payload))
	envelope[0] = 0
	binary.BigEndian.PutUint32(envelope[1:5], uint32(len(payload)))
	copy(envelope[5:], payload)
	return envelope, nil
}

func readEnvdEnvelope(r io.Reader) (uint8, []byte, error) {
	header := make([]byte, 5)
	if _, err := io.ReadFull(r, header); err != nil {
		if err == io.EOF {
			return 0, nil, io.EOF
		}
		if err == io.ErrUnexpectedEOF {
			return 0, nil, io.ErrUnexpectedEOF
		}
		return 0, nil, err
	}

	flags := header[0]
	size := binary.BigEndian.Uint32(header[1:5])
	payload := make([]byte, size)
	if _, err := io.ReadFull(r, payload); err != nil {
		if err == io.EOF {
			return 0, nil, io.ErrUnexpectedEOF
		}
		return 0, nil, err
	}
	return flags, payload, nil
}

func (s *envdPtyStream) readMessage() (*envdStreamMessage, error) {
	flags, payload, err := readEnvdEnvelope(s.resp.Body)
	if err != nil {
		return nil, err
	}
	if flags&envdCompressedEnvelopeFlag != 0 {
		return nil, fmt.Errorf("envd stream uses compressed envelopes, which are unsupported")
	}
	if flags&envdEndStreamEnvelopeFlag != 0 {
		var end envdEndStreamMessage
		if err := json.Unmarshal(payload, &end); err != nil {
			return nil, fmt.Errorf("decode envd end-stream message: %w", err)
		}
		if endErr := end.Error.toError(); endErr != nil {
			return nil, endErr
		}
		return nil, io.EOF
	}

	var msg envdStreamMessage
	if err := json.Unmarshal(payload, &msg); err != nil {
		return nil, fmt.Errorf("decode envd stream message: %w", err)
	}
	return &msg, nil
}

func waitEnvdPtyStream(
	stream *envdPtyStream,
	onStdout func(string),
	onStderr func(string),
	onKeepalive func(),
) (*envdPtyResult, error) {
	for {
		msg, err := stream.readMessage()
		if err != nil {
			return nil, err
		}
		if msg == nil || msg.Event == nil {
			continue
		}

		switch {
		case msg.Event.Start != nil:
			continue
		case msg.Event.Keepalive != nil:
			if onKeepalive != nil {
				onKeepalive()
			}
			continue
		case msg.Event.Data != nil:
			data := msg.Event.Data
			if len(data.Stdout) > 0 && onStdout != nil {
				onStdout(string(data.Stdout))
			}
			if len(data.Stderr) > 0 && onStderr != nil {
				onStderr(string(data.Stderr))
			}
			if len(data.Pty) > 0 && onStdout != nil {
				onStdout(string(data.Pty))
			}
		case msg.Event.End != nil:
			result := &envdPtyResult{ExitCode: msg.Event.End.ExitCode}
			if msg.Event.End.Error != nil {
				result.Error = *msg.Event.End.Error
			}
			return result, nil
		}
	}
}

func buildEnvdRequest(
	ctx context.Context,
	route *service.SandboxResolvedRoute,
	body []byte,
	user string,
) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, route.URL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Connect-Protocol-Version", envdProtocolVersion)
	req.Header.Set("Content-Type", envdStreamingContentType)
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("Connect-Accept-Encoding", "identity")
	req.Header.Set(envdKeepalivePingHeader, fmt.Sprintf("%d", envdKeepaliveIntervalSec))
	for k, v := range route.Headers {
		req.Header.Set(k, v)
	}
	if auth := envdAuthHeader(user); auth != "" {
		req.Header.Set("Authorization", auth)
	}
	return req, nil
}

func envdErrorFromResponse(resp *http.Response) error {
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 32*1024))
	if len(body) == 0 {
		return fmt.Errorf("HTTP status %s", resp.Status)
	}
	return fmt.Errorf("HTTP status %s: %s", resp.Status, strings.TrimSpace(string(body)))
}

func openEnvdPtyStartStream(
	ctx context.Context,
	route *service.SandboxResolvedRoute,
	user string,
	cwd string,
	cols uint32,
	rows uint32,
) (*envdPtyStream, uint32, error) {
	process := &envdProcessConfig{
		Cmd:  "/bin/bash",
		Args: []string{"-i", "-l"},
		Envs: envdDefaultShellEnvs(),
	}
	if cwd != "" {
		process.Cwd = &cwd
	}
	stdin := true

	body, err := envdEnvelopeJSON(&envdStartRequest{
		Process: process,
		PTY: &envdPTY{
			Size: &envdPTYSize{
				Cols: cols,
				Rows: rows,
			},
		},
		Stdin: &stdin,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("encode envd start request: %w", err)
	}

	req, err := buildEnvdRequest(ctx, route, body, user)
	if err != nil {
		return nil, 0, fmt.Errorf("build envd start request: %w", err)
	}

	resp, err := envdStreamHTTPClient.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("start envd PTY stream: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, 0, envdErrorFromResponse(resp)
	}

	stream := &envdPtyStream{resp: resp}
	msg, err := stream.readMessage()
	if err != nil {
		stream.close()
		return nil, 0, fmt.Errorf("read envd PTY start event: %w", err)
	}
	if msg == nil || msg.Event == nil || msg.Event.Start == nil {
		stream.close()
		return nil, 0, fmt.Errorf("envd PTY start stream did not return a start event")
	}
	return stream, msg.Event.Start.PID, nil
}

func openEnvdPtyConnectStream(
	ctx context.Context,
	route *service.SandboxResolvedRoute,
	pid uint32,
) (*envdPtyStream, error) {
	body, err := envdEnvelopeJSON(&envdConnectRequest{
		Process: &envdProcessSelector{PID: &pid},
	})
	if err != nil {
		return nil, fmt.Errorf("encode envd connect request: %w", err)
	}

	req, err := buildEnvdRequest(ctx, route, body, "")
	if err != nil {
		return nil, fmt.Errorf("build envd connect request: %w", err)
	}

	resp, err := envdStreamHTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("connect envd PTY stream: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, envdErrorFromResponse(resp)
	}

	stream := &envdPtyStream{resp: resp}
	msg, err := stream.readMessage()
	if err != nil {
		stream.close()
		return nil, fmt.Errorf("read envd PTY connect event: %w", err)
	}
	if msg == nil || msg.Event == nil || msg.Event.Start == nil {
		stream.close()
		return nil, fmt.Errorf("envd PTY connect stream did not return a start event")
	}
	return stream, nil
}

func resolveEnvdRoute(routeContext *service.SandboxRouteContext, path string) (*service.SandboxResolvedRoute, error) {
	if routeContext == nil {
		return nil, fmt.Errorf("sandbox route context is unavailable")
	}
	return routeContext.ResolveEnvdPath(path)
}
