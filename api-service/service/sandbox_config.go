package service

import (
	"strings"

	sandbox "git.garena.com/shopee/common/agent-sandbox/agent-sandbox-go"
)

const (
	sandboxLiveAPIPath    = "/sandbox/live/"
	sandboxNonliveAPIPath = "/sandbox/nonlive/"

	sandboxLiveTunnelSecureDomain    = "sandbox-router.tunnel.sgw.shopee.io"
	sandboxLiveTunnelPublicDomain    = "sandbox-router-public.tunnel.sgw.shopee.io"
	sandboxNonliveTunnelSecureDomain = "sandbox-router.tunnel.sgw.test.shopee.io"
	sandboxNonliveTunnelPublicDomain = "sandbox-router-public.tunnel.sgw.test.shopee.io"
)

func newSandboxConnectionConfig(apiKey, apiURL string) sandbox.ConnectionConfig {
	config := sandbox.ConnectionConfig{
		APIKey: apiKey,
	}
	if apiURL != "" {
		config.APIURL = apiURL
	}

	config = sandbox.FillDefaultConnectionConfig(config)
	overrideSandboxTunnelDomainsFromAPIURL(&config, apiURL)
	return config
}

func overrideSandboxTunnelDomainsFromAPIURL(config *sandbox.ConnectionConfig, apiURL string) {
	if config == nil {
		return
	}

	normalizedAPIURL := strings.ToLower(strings.TrimSpace(apiURL))
	switch {
	case strings.Contains(normalizedAPIURL, sandboxLiveAPIPath):
		config.TunnelSecureDomain = sandboxLiveTunnelSecureDomain
		config.TunnelPublicDomain = sandboxLiveTunnelPublicDomain
	case strings.Contains(normalizedAPIURL, sandboxNonliveAPIPath):
		config.TunnelSecureDomain = sandboxNonliveTunnelSecureDomain
		config.TunnelPublicDomain = sandboxNonliveTunnelPublicDomain
	}
}
