package controller

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"api-service/service"
)

func testEnvdEnvelope(t *testing.T, flags uint8, payload any) []byte {
	t.Helper()

	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("json.Marshal() failed: %v", err)
	}

	buf := make([]byte, 5+len(data))
	buf[0] = flags
	binary.BigEndian.PutUint32(buf[1:5], uint32(len(data)))
	copy(buf[5:], data)
	return buf
}

func TestEnvdPtyStreamReadMessage(t *testing.T) {
	stream := &envdPtyStream{
		resp: &http.Response{
			Body: io.NopCloser(bytes.NewReader(
				testEnvdEnvelope(t, 0, envdStreamMessage{
					Event: &envdProcessEvent{
						Start: &envdStartEvent{PID: 82},
					},
				}),
			)),
		},
	}

	msg, err := stream.readMessage()
	if err != nil {
		t.Fatalf("readMessage() returned error: %v", err)
	}
	if msg == nil || msg.Event == nil || msg.Event.Start == nil {
		t.Fatalf("expected start event, got %#v", msg)
	}
	if msg.Event.Start.PID != 82 {
		t.Fatalf("expected pid 82, got %d", msg.Event.Start.PID)
	}
}

func TestEnvdPtyStreamReadEndStreamError(t *testing.T) {
	stream := &envdPtyStream{
		resp: &http.Response{
			Body: io.NopCloser(bytes.NewReader(
				testEnvdEnvelope(t, envdEndStreamEnvelopeFlag, envdEndStreamMessage{
					Error: &envdWireError{
						Code:    "not_found",
						Message: "process with pid 82 not found",
					},
				}),
			)),
		},
	}

	_, err := stream.readMessage()
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "process with pid 82 not found") {
		t.Fatalf("expected not found error, got %v", err)
	}
}

func TestWaitEnvdPtyStreamConsumesDataAndEnd(t *testing.T) {
	var stdout strings.Builder
	var stderr strings.Builder

	payload := bytes.NewBuffer(nil)
	payload.Write(testEnvdEnvelope(t, 0, envdStreamMessage{
		Event: &envdProcessEvent{
			Data: &envdDataEvent{Pty: []byte("hello\n")},
		},
	}))
	payload.Write(testEnvdEnvelope(t, 0, envdStreamMessage{
		Event: &envdProcessEvent{
			End: &envdEndEvent{ExitCode: 0},
		},
	}))

	stream := &envdPtyStream{
		resp: &http.Response{Body: io.NopCloser(bytes.NewReader(payload.Bytes()))},
	}

	result, err := waitEnvdPtyStream(
		stream,
		func(s string) { stdout.WriteString(s) },
		func(s string) { stderr.WriteString(s) },
		nil,
	)
	if err != nil {
		t.Fatalf("waitEnvdPtyStream() returned error: %v", err)
	}
	if result == nil {
		t.Fatal("expected result, got nil")
	}
	if result.ExitCode != 0 {
		t.Fatalf("expected exit code 0, got %d", result.ExitCode)
	}
	if stdout.String() != "hello\n" {
		t.Fatalf("expected stdout hello, got %q", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("expected empty stderr, got %q", stderr.String())
	}
}

func TestEnvdWireErrorToError(t *testing.T) {
	err := (&envdWireError{Code: "unavailable", Message: "upstream unavailable"}).toError()
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "upstream unavailable") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestOpenEnvdPtyStartStreamSetsStdin(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Connect-Protocol-Version"); got != envdProtocolVersion {
			t.Fatalf("expected Connect-Protocol-Version %q, got %q", envdProtocolVersion, got)
		}

		flags, payload, err := readEnvdEnvelope(r.Body)
		if err != nil {
			t.Fatalf("readEnvdEnvelope() failed: %v", err)
		}
		if flags != 0 {
			t.Fatalf("expected uncompressed envelope, got flags=%d", flags)
		}

		var req envdStartRequest
		if err := json.Unmarshal(payload, &req); err != nil {
			t.Fatalf("json.Unmarshal() failed: %v", err)
		}
		if req.Stdin == nil {
			t.Fatal("expected stdin flag to be set")
		}
		if !*req.Stdin {
			t.Fatal("expected stdin flag to be true")
		}

		body := testEnvdEnvelope(t, 0, envdStreamMessage{
			Event: &envdProcessEvent{
				Start: &envdStartEvent{PID: 91},
			},
		})
		w.WriteHeader(http.StatusOK)
		if _, err := w.Write(body); err != nil {
			t.Fatalf("w.Write() failed: %v", err)
		}
	}))
	defer server.Close()

	stream, pid, err := openEnvdPtyStartStream(
		context.Background(),
		&service.SandboxResolvedRoute{URL: server.URL},
		"user",
		"/tmp",
		120,
		40,
	)
	if err != nil {
		t.Fatalf("openEnvdPtyStartStream() returned error: %v", err)
	}
	defer stream.close()

	if pid != 91 {
		t.Fatalf("expected pid 91, got %d", pid)
	}
}
