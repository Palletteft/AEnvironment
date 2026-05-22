package service

import (
	"bytes"
	"io"
	"net/http"
	"strings"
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
			if r.URL.Path != "/env-detail" {
				t.Fatalf("unexpected path: %s", r.URL.Path)
			}
			if got := r.URL.Query().Get("name"); got != "demo-env" {
				t.Fatalf("unexpected name query: %q", got)
			}
			if got := r.URL.Query().Get("version"); got != "" {
				t.Fatalf("unexpected version query: %q", got)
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
			switch r.URL.Query().Get("version") {
			case "":
				body = `{"success":true,"code":0,"message":"","data":{"name":"demo-env","version":"2.0.0","versions":["2.0.0","1.0.0"]}}`
			case "1.0.0":
				body = `{"success":true,"code":0,"message":"","data":{"name":"demo-env","version":"1.0.0","versions":["2.0.0","1.0.0"]}}`
			default:
				t.Fatalf("unexpected query: %s", r.URL.RawQuery)
			}
			if r.URL.Path != "/env-detail" {
				t.Fatalf("unexpected path: %s", r.URL.Path)
			}
			if r.URL.Query().Get("name") != "demo-env" {
				t.Fatalf("unexpected name query: %q", r.URL.Query().Get("name"))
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

func TestBackendClientGetEnvDetailUsesQueryEncodingForSpecialNames(t *testing.T) {
	t.Helper()

	client, err := NewBackendClient("http://envhub.test/", 8, time.Minute)
	if err != nil {
		t.Fatalf("NewBackendClient failed: %v", err)
	}
	rawName := "bad/name%?# env"
	client.httpClient = &http.Client{
		Transport: backendClientRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path != "/env-detail" {
				t.Fatalf("unexpected path: %s", r.URL.Path)
			}
			if got := r.URL.Query().Get("name"); got != rawName {
				t.Fatalf("unexpected name query: %q", got)
			}
			if got := r.URL.Query().Get("version"); got != "1.0.0" {
				t.Fatalf("unexpected version query: %q", got)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body: io.NopCloser(bytes.NewBufferString(
					`{"success":true,"code":0,"message":"","data":{"name":"bad/name%?# env","version":"1.0.0","versions":["1.0.0"]}}`,
				)),
			}, nil
		}),
	}

	env, err := client.GetEnvByVersion(rawName, "1.0.0")
	if err != nil {
		t.Fatalf("GetEnvByVersion failed: %v", err)
	}
	if env.Name != rawName {
		t.Fatalf("unexpected env name: %s", env.Name)
	}
}

func TestBackendClientUpdateEnvWarmPoolSizeMergesDeployConfig(t *testing.T) {
	client, err := NewBackendClient("http://envhub.test", 8, time.Minute)
	if err != nil {
		t.Fatalf("NewBackendClient failed: %v", err)
	}
	var calls []struct {
		method string
		path   string
		body   string
	}
	client.httpClient = &http.Client{
		Transport: backendClientRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			var body string
			if r.Body != nil {
				raw, _ := io.ReadAll(r.Body)
				body = string(raw)
			}
			calls = append(calls, struct {
				method string
				path   string
				body   string
			}{method: r.Method, path: r.URL.Path, body: body})

			if r.Method == http.MethodGet {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body: io.NopCloser(bytes.NewBufferString(
						`{"success":true,"code":0,"message":"","data":{"name":"demo","version":"1.0.0","deployConfig":{"cpu":"2C","memory":"4Gi"},"versions":["1.0.0"]}}`,
					)),
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(bytes.NewBufferString(`{"success":true,"data":true}`)),
			}, nil
		}),
	}

	env, err := client.UpdateEnvWarmPoolSize("demo", "1.0.0", 3)
	if err != nil {
		t.Fatalf("UpdateEnvWarmPoolSize failed: %v", err)
	}
	if env.DeployConfig["warm_pool_size"] != int32(3) {
		t.Fatalf("expected env deployConfig warm_pool_size=3, got %#v", env.DeployConfig)
	}
	if len(calls) != 2 {
		t.Fatalf("expected GET and PUT calls, got %d", len(calls))
	}
	if calls[0].method != http.MethodGet || calls[0].path != "/env-detail" {
		t.Fatalf("unexpected first call: %#v", calls[0])
	}
	if calls[1].method != http.MethodPut || calls[1].path != "/env/demo/1.0.0" {
		t.Fatalf("unexpected second call: %#v", calls[1])
	}
	if !strings.Contains(calls[1].body, `"warm_pool_size":3`) {
		t.Fatalf("expected warm_pool_size in update body, got %s", calls[1].body)
	}
	if !strings.Contains(calls[1].body, `"cpu":"2C"`) {
		t.Fatalf("expected existing deployConfig to be preserved, got %s", calls[1].body)
	}
}
