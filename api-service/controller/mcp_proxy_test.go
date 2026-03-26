package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"api-service/constants"

	"github.com/gin-gonic/gin"
)

func TestMCPGatewayHTTPProxyRewritesHostHeader(t *testing.T) {
	gin.SetMode(gin.TestMode)

	type backendResponse struct {
		Host string `json:"host"`
		Path string `json:"path"`
	}

	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(backendResponse{
			Host: r.Host,
			Path: r.URL.Path,
		})
	}))
	defer backend.Close()

	router := gin.New()
	NewMCPGateway(router.Group("/"), nil)

	proxyServer := httptest.NewServer(router)
	defer proxyServer.Close()

	req, err := http.NewRequest(http.MethodGet, proxyServer.URL+"/functions/list", nil)
	if err != nil {
		t.Fatalf("failed to create proxy request: %v", err)
	}
	req.Host = "compass.llm.test.shopee.io"
	req.Header.Set(constants.HeaderMCPServerURL, backend.URL)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("proxy request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", resp.StatusCode)
	}

	var got backendResponse
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatalf("failed to parse backend response: %v", err)
	}

	backendURL, err := url.Parse(backend.URL)
	if err != nil {
		t.Fatalf("failed to parse backend URL: %v", err)
	}

	if got.Host != backendURL.Host {
		t.Fatalf("expected proxied Host %q, got %q", backendURL.Host, got.Host)
	}
	if got.Path != "/functions/list" {
		t.Fatalf("expected proxied path %q, got %q", "/functions/list", got.Path)
	}
}
