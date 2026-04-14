package common

import "testing"

func TestCompassBaseURLPrefersExplicitEnv(t *testing.T) {
	t.Setenv("COMPASS_BASE_URL", "https://custom.example.com")
	t.Setenv("env", "live")

	if got := CompassBaseURL(); got != "https://custom.example.com" {
		t.Fatalf("CompassBaseURL() = %q, want %q", got, "https://custom.example.com")
	}
}

func TestCompassBaseURLUsesLiveFallback(t *testing.T) {
	t.Setenv("COMPASS_BASE_URL", "")
	t.Setenv("env", "live")

	if got := CompassBaseURL(); got != "https://compass.llm.shopee.io" {
		t.Fatalf("CompassBaseURL() = %q, want %q", got, "https://compass.llm.shopee.io")
	}
}

func TestCompassBaseURLUsesTestFallbackOutsideLive(t *testing.T) {
	t.Setenv("COMPASS_BASE_URL", "")
	t.Setenv("env", "dev")

	if got := CompassBaseURL(); got != "https://compass.llm.test.shopee.io" {
		t.Fatalf("CompassBaseURL() = %q, want %q", got, "https://compass.llm.test.shopee.io")
	}
}
