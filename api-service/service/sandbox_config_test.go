package service

import "testing"

func TestNewSandboxConnectionConfig_UsesLiveTunnelDomainsForLiveAPIURL(t *testing.T) {
	t.Parallel()

	config := newSandboxConnectionConfig("legacy-key-without-env-metadata", "https://space.shopee.io/apis/sts/sandbox/live/sb")

	if config.APIURL != "https://space.shopee.io/apis/sts/sandbox/live/sb" {
		t.Fatalf("expected live api url, got %q", config.APIURL)
	}
	if config.TunnelSecureDomain != sandboxLiveTunnelSecureDomain {
		t.Fatalf("expected live secure domain %q, got %q", sandboxLiveTunnelSecureDomain, config.TunnelSecureDomain)
	}
	if config.TunnelPublicDomain != sandboxLiveTunnelPublicDomain {
		t.Fatalf("expected live public domain %q, got %q", sandboxLiveTunnelPublicDomain, config.TunnelPublicDomain)
	}
}

func TestNewSandboxConnectionConfig_UsesNonliveTunnelDomainsForNonliveAPIURL(t *testing.T) {
	t.Parallel()

	config := newSandboxConnectionConfig("legacy-key-without-env-metadata", "https://space.shopee.io/apis/sts/sandbox/nonlive/sb")

	if config.APIURL != "https://space.shopee.io/apis/sts/sandbox/nonlive/sb" {
		t.Fatalf("expected nonlive api url, got %q", config.APIURL)
	}
	if config.TunnelSecureDomain != sandboxNonliveTunnelSecureDomain {
		t.Fatalf("expected nonlive secure domain %q, got %q", sandboxNonliveTunnelSecureDomain, config.TunnelSecureDomain)
	}
	if config.TunnelPublicDomain != sandboxNonliveTunnelPublicDomain {
		t.Fatalf("expected nonlive public domain %q, got %q", sandboxNonliveTunnelPublicDomain, config.TunnelPublicDomain)
	}
}

func TestNewSandboxConnectionConfig_LeavesDefaultBehaviorWithoutAPIURL(t *testing.T) {
	t.Parallel()

	config := newSandboxConnectionConfig("legacy-key-without-env-metadata", "")

	if config.TunnelSecureDomain != sandboxNonliveTunnelSecureDomain {
		t.Fatalf("expected default secure domain %q, got %q", sandboxNonliveTunnelSecureDomain, config.TunnelSecureDomain)
	}
	if config.TunnelPublicDomain != sandboxNonliveTunnelPublicDomain {
		t.Fatalf("expected default public domain %q, got %q", sandboxNonliveTunnelPublicDomain, config.TunnelPublicDomain)
	}
}
