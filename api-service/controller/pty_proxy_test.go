package controller

import (
	"errors"
	"testing"
)

func TestIsSandboxSDKRetryableStreamError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "sandbox timeout",
			err:  errors.New("rpc error: code = DeadlineExceeded desc = context deadline exceeded while exceeding 'Timeout'"),
			want: true,
		},
		{
			name: "unexpected eof",
			err:  errors.New("internal: protocol error: unexpected EOF"),
			want: true,
		},
		{
			name: "plain eof",
			err:  errors.New("EOF"),
			want: true,
		},
		{
			name: "wrapped eof",
			err:  errors.New("connect envd PTY stream: EOF"),
			want: true,
		},
		{
			name: "bad gateway",
			err:  errors.New("HTTP status 502 Bad Gateway: upstream unavailable"),
			want: true,
		},
		{
			name: "connect unavailable",
			err:  errors.New("rpc error: code = Unavailable desc = upstream connect error"),
			want: true,
		},
		{
			name: "connection reset",
			err:  errors.New("read tcp 127.0.0.1:1234->127.0.0.1:5678: connection reset by peer"),
			want: true,
		},
		{
			name: "non retryable",
			err:  errors.New("permission denied"),
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isSandboxSDKRetryableStreamError(tt.err); got != tt.want {
				t.Fatalf("isSandboxSDKRetryableStreamError(%q) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}
