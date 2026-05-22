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

package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	log "api-service/logger"

	backendmodel "envhub/models"
	"io"
	"net/http"

	"api-service/models"

	lru "github.com/hashicorp/golang-lru/v2"
	"github.com/mark3labs/mcp-go/mcp"
)

type BackendClientInterface interface {
	ValidateToken(token string) (*backendmodel.Token, error)
}

// BackendClient Backend service client
type BackendClient struct {
	baseURL    string
	httpClient *http.Client
	cache      *lru.Cache[string, cachedToken] // Cache token -> Token object (nil means invalid)
	ttl        time.Duration                   // TTL controls cache expiration (for passive invalidation)
}

type envWithVersions struct {
	*backendmodel.Env
	Versions          []string               `json:"versions"`
	DeployConfigCamel map[string]interface{} `json:"deployConfig"`
}

// cachedToken represents a cache item with expiration time
type cachedToken struct {
	value    *backendmodel.Token
	expireAt time.Time
}

// NewBackendClient creates a Backend client
// maxCacheEntries: maximum cache entries, 0 means unlimited (recommend setting a reasonable value)
// ttl: cache expiration time, 0 means never expires (not recommended)
func NewBackendClient(backendAddr string, maxCacheEntries int, ttl time.Duration) (*BackendClient, error) {
	if maxCacheEntries <= 0 {
		maxCacheEntries = 1000 // Default 1000 entries
	}
	if ttl <= 0 {
		ttl = 1 * time.Minute // Default 1 minute
	}
	cache, err := lru.New[string, cachedToken](maxCacheEntries)
	if err != nil {
		return nil, fmt.Errorf("failed to create cache: %w", err)
	}
	client := &BackendClient{
		baseURL: backendAddr,
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
		cache: cache,
		ttl:   ttl,
	}
	// Start periodic cleanup task (actively delete expired items)
	if ttl > 0 {
		go client.startCleanup(ttl, context.Background())
	}
	return client, nil
}

// startCleanup periodically cleans expired cache (simple TTL implementation)
// Current approach: doesn't clear on each cleanup, relies on external TTL check; better approach is to record timestamp
// Left empty here as a future extension point (e.g., combine time.Now() + expTime storage)
func (c *BackendClient) startCleanup(interval time.Duration, ctx context.Context) {
	ticker := time.NewTicker(interval / 2) // Scan every half-TTL
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			now := time.Now()
			// Get all current keys (snapshot)
			keys := c.cache.Keys() // Note: Keys() returns ordered list, not real-time view

			var expiredKeys []string
			for _, key := range keys {
				if val, ok := c.cache.Peek(key); ok { // Peek doesn't update LRU order
					if now.After(val.expireAt) {
						expiredKeys = append(expiredKeys, key)
					}
				}
			}

			// Batch delete expired keys
			for _, key := range expiredKeys {
				c.cache.Remove(key)
			}

			if len(expiredKeys) > 0 {
				log.Infof("Cleaned up %d expired tokens from cache", len(expiredKeys))
			}
		}
	}
}

// GetEnvByVersion fetches environment
// GET /env/{name}/{version}
func (c *BackendClient) GetEnvByVersion(name, version string) (*backendmodel.Env, error) {
	return c.getEnvDetail(name, version)
}

// GetEnvLatest fetches the latest version of an environment.
// GET /env/{name}
func (c *BackendClient) GetEnvLatest(name string) (*backendmodel.Env, error) {
	return c.getEnvDetail(name, "")
}

func (c *BackendClient) getEnvDetail(name, version string) (*backendmodel.Env, error) {
	endpoint := fmt.Sprintf("%s/env-detail", strings.TrimRight(c.baseURL, "/"))

	httpReq, err := http.NewRequest("GET", endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %v", err)
	}
	query := httpReq.URL.Query()
	query.Set("name", name)
	if version != "" {
		query.Set("version", version)
	}
	httpReq.URL.RawQuery = query.Encode()

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %v", err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			log.Warnf("failed to close response body: %v", closeErr)
		}
	}()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %v", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("request failed with status: %d, body: %s", resp.StatusCode, string(body))
	}
	var envResp models.ClientResponse[envWithVersions]
	if err := json.Unmarshal(body, &envResp); err != nil {
		return nil, fmt.Errorf("failed to unmarshal response: %v", err)
	}
	if envResp.Data.Env == nil {
		return nil, fmt.Errorf("environment payload is empty")
	}
	envResp.Data.Env.Versions = envResp.Data.Versions
	if envResp.Data.Env.DeployConfig == nil {
		envResp.Data.Env.DeployConfig = envResp.Data.DeployConfigCamel
	}
	return envResp.Data.Env, nil
}

// GetEnv fetches an environment by explicit version, or the latest version when version is empty.
func (c *BackendClient) GetEnv(name, version string) (*backendmodel.Env, error) {
	if version == "" {
		return c.GetEnvLatest(name)
	}
	return c.GetEnvByVersion(name, version)
}

// ValidateToken validates if token is valid and caches its information
// Returns: (is valid, error)
func (c *BackendClient) ValidateToken(token string) (*backendmodel.Token, error) {
	if token == "" {
		return nil, nil
	}

	// 1. Try to read from cache and validate expiration
	if cached, ok := c.cache.Get(token); ok {
		if time.Now().Before(cached.expireAt) {
			// Valid: return value (may be nil, indicating invalid token is cached)
			return cached.value, nil
		} else {
			// Expired, remove
			c.cache.Remove(token)
		}
	}

	// 2. Cache miss or expired, request backend
	url := fmt.Sprintf("%s/token/validate/%s", c.baseURL, token)
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http request failed: %w", err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			log.Warnf("failed to close response body: %v", closeErr)
		}
	}()

	// 3. Parse response
	var tokenResp models.ClientResponse[*backendmodel.Token]
	if err := json.NewDecoder(resp.Body).Decode(&tokenResp); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	// 4. Determine validity and write to cache with TTL
	var tokenValue *backendmodel.Token
	isValid := tokenResp.Success && tokenResp.Code == 0 && tokenResp.Data != nil
	if isValid {
		tokenValue = tokenResp.Data
	} // Otherwise nil (cache penetration protection)

	// Calculate expiration time
	expireAt := time.Now().Add(c.ttl)

	// Write to cache
	c.cache.Add(token, cachedToken{
		value:    tokenValue,
		expireAt: expireAt,
	})

	return tokenValue, nil
}

// UpdateEnvTools updates the tools field of an environment in envhub
// PUT /env/{name}/{version} with only tools field
func (c *BackendClient) UpdateEnvTools(name, version string, tools []mcp.Tool) error {
	url := fmt.Sprintf("%s/env/%s/%s", c.baseURL, name, version)
	log.Debugf("[UpdateEnvTools] sending update request to envhub name=%s version=%s toolCount=%d", name, version, len(tools))

	body, err := json.Marshal(map[string]interface{}{"tools": tools})
	if err != nil {
		return fmt.Errorf("failed to marshal tools: %v", err)
	}

	httpReq, err := http.NewRequest("PUT", url, bytes.NewBuffer(body))
	if err != nil {
		return fmt.Errorf("failed to create request: %v", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		log.Errorf("[UpdateEnvTools] request failed name=%s version=%s: %v", name, version, err)
		return fmt.Errorf("failed to send request: %v", err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			log.Warnf("failed to close response body: %v", closeErr)
		}
	}()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		log.Errorf("[UpdateEnvTools] envhub returned non-200 name=%s version=%s status=%d", name, version, resp.StatusCode)
		return fmt.Errorf("request failed with status: %d, body: %s", resp.StatusCode, truncateBody(respBody))
	}

	log.Infof("[UpdateEnvTools] tools updated successfully name=%s version=%s toolCount=%d", name, version, len(tools))
	return nil
}

// UpdateEnvWarmPoolSize updates deployConfig.warm_pool_size for one environment version.
func (c *BackendClient) UpdateEnvWarmPoolSize(name, version string, warmPoolSize int32) (*backendmodel.Env, error) {
	if warmPoolSize < 0 {
		return nil, fmt.Errorf("warm_pool_size must be >= 0")
	}

	env, err := c.GetEnvByVersion(name, version)
	if err != nil {
		return nil, err
	}
	if env == nil {
		return nil, fmt.Errorf("environment not found")
	}
	deployConfig := make(map[string]interface{}, len(env.DeployConfig)+1)
	for key, value := range env.DeployConfig {
		deployConfig[key] = value
	}
	deployConfig["warm_pool_size"] = warmPoolSize

	url := fmt.Sprintf("%s/env/%s/%s", c.baseURL, name, version)
	body, err := json.Marshal(map[string]interface{}{"deployConfig": deployConfig})
	if err != nil {
		return nil, fmt.Errorf("failed to marshal deployConfig: %v", err)
	}

	httpReq, err := http.NewRequest("PUT", url, bytes.NewBuffer(body))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %v", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %v", err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			log.Warnf("failed to close response body: %v", closeErr)
		}
	}()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("request failed with status: %d, body: %s", resp.StatusCode, truncateBody(respBody))
	}

	env.DeployConfig = deployConfig
	return env, nil
}

// UpdateEnvStatus updates the status field of an environment in envhub.
func (c *BackendClient) UpdateEnvStatus(name, version, status string) error {
	url := fmt.Sprintf("%s/env/%s/%s", c.baseURL, name, version)
	log.Debugf("[UpdateEnvStatus] sending status update to envhub name=%s version=%s status=%s", name, version, status)

	body, err := json.Marshal(map[string]interface{}{"status": status})
	if err != nil {
		return fmt.Errorf("failed to marshal status: %v", err)
	}

	httpReq, err := http.NewRequest("PUT", url, bytes.NewBuffer(body))
	if err != nil {
		return fmt.Errorf("failed to create request: %v", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		log.Errorf("[UpdateEnvStatus] request failed name=%s version=%s status=%s: %v", name, version, status, err)
		return fmt.Errorf("failed to send request: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		log.Errorf("[UpdateEnvStatus] envhub returned non-200 name=%s version=%s status=%s httpStatus=%d", name, version, status, resp.StatusCode)
		return fmt.Errorf("request failed with status: %d, body: %s", resp.StatusCode, truncateBody(respBody))
	}

	log.Infof("[UpdateEnvStatus] status updated successfully name=%s version=%s status=%s", name, version, status)
	return nil
}

func (c *BackendClient) SearchDatasource(scenario, key string) (string, error) {
	url := fmt.Sprintf("%s/data?scenario=%s&instance=%s", c.baseURL, scenario, key)

	httpReq, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return "", fmt.Errorf("failed to create request: %v", err)
	}

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return "", fmt.Errorf("failed to send request: %v", err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			log.Warnf("failed to close response body: %v", closeErr)
		}
	}()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("failed to read response body: %v", err)
	}

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("request failed with status: %d, body: %s", resp.StatusCode, string(body))
	}
	var searchResp models.ClientResponse[interface{}]
	if err := json.Unmarshal(body, &searchResp); err != nil {
		return "", fmt.Errorf("failed to unmarshal response: %v", err)
	}
	target := searchResp.Data
	if target == nil {
		return "", nil
	}
	if m, ok := target.(map[string]interface{}); ok {
		if nameVal, exists := m["image"]; exists {
			if name, ok := nameVal.(string); ok {
				return name, nil
			}
		}
	}
	return "", nil
}
