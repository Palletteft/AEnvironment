package service

import (
	"bytes"
	"io"
	"net/http"
	"testing"
	"time"
)

type backendClientRoundTripFunc func(*http.Request) (*http.Response, error)

func (f backendClientRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestBackendClientGetEnvLatest(t *testing.T) {
	t.Helper()

	client, err := NewBackendClient("http://envhub.test", 8, time.Minute)
	if err != nil {
		t.Fatalf("NewBackendClient failed: %v", err)
	}
	client.httpClient = &http.Client{
		Transport: backendClientRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path != "/env/demo-env" {
				t.Fatalf("unexpected path: %s", r.URL.Path)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body: io.NopCloser(bytes.NewBufferString(
					`{"success":true,"code":0,"message":"","data":{"name":"demo-env","version":"2.0.0","versions":["2.0.0","1.0.0"]}}`,
				)),
			}, nil
		}),
	}

	env, err := client.GetEnvLatest("demo-env")
	if err != nil {
		t.Fatalf("GetEnvLatest failed: %v", err)
	}
	if env.Name != "demo-env" {
		t.Fatalf("unexpected env name: %s", env.Name)
	}
	if env.Version != "2.0.0" {
		t.Fatalf("unexpected env version: %s", env.Version)
	}
}

func TestBackendClientGetEnvUsesLatestWhenVersionEmpty(t *testing.T) {
	t.Helper()

	client, err := NewBackendClient("http://envhub.test", 8, time.Minute)
	if err != nil {
		t.Fatalf("NewBackendClient failed: %v", err)
	}
	client.httpClient = &http.Client{
		Transport: backendClientRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			var body string
			switch r.URL.Path {
			case "/env/demo-env":
				body = `{"success":true,"code":0,"message":"","data":{"name":"demo-env","version":"2.0.0","versions":["2.0.0","1.0.0"]}}`
			case "/env/demo-env/1.0.0":
				body = `{"success":true,"code":0,"message":"","data":{"name":"demo-env","version":"1.0.0"}}`
			default:
				t.Fatalf("unexpected path: %s", r.URL.Path)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(bytes.NewBufferString(body)),
			}, nil
		}),
	}

	latestEnv, err := client.GetEnv("demo-env", "")
	if err != nil {
		t.Fatalf("GetEnv latest failed: %v", err)
	}
	if latestEnv.Version != "2.0.0" {
		t.Fatalf("unexpected latest version: %s", latestEnv.Version)
	}

	versionedEnv, err := client.GetEnv("demo-env", "1.0.0")
	if err != nil {
		t.Fatalf("GetEnv versioned failed: %v", err)
	}
	if versionedEnv.Version != "1.0.0" {
		t.Fatalf("unexpected versioned env version: %s", versionedEnv.Version)
	}
}
