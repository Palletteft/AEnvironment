package controller

import "testing"

func TestValidateEnvServiceIDAcceptsSafeNames(t *testing.T) {
	got, err := validateEnvServiceID(" env-name_1.0@live ")
	if err != nil {
		t.Fatalf("validateEnvServiceID returned error: %v", err)
	}
	if got != "env-name_1.0@live" {
		t.Fatalf("expected trimmed id, got %q", got)
	}
}

func TestValidateEnvServiceIDRejectsURLControlCharacters(t *testing.T) {
	for _, rawID := range []string{"", "%2Fservice", "service%2Fchild", "service%3Fx=1", "http%3A%2F%2Fservice"} {
		if _, err := validateEnvServiceID(rawID); err == nil {
			t.Fatalf("expected %q to be rejected", rawID)
		}
	}
}

func TestValidateEnvServiceFilterNameAllowsEmptyName(t *testing.T) {
	got, err := validateEnvServiceFilterName(" ")
	if err != nil {
		t.Fatalf("validateEnvServiceFilterName returned error: %v", err)
	}
	if got != "" {
		t.Fatalf("expected empty filter name, got %q", got)
	}
}

func TestValidateEnvServiceFilterNameRejectsURLControlCharacters(t *testing.T) {
	for _, rawName := range []string{"env%2Fname", "env%3Fx%3D1", "http%3A%2F%2Fenv"} {
		if _, err := validateEnvServiceFilterName(rawName); err == nil {
			t.Fatalf("expected %q to be rejected", rawName)
		}
	}
}
