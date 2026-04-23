package service

import (
	"strings"
	"testing"
)

func TestValidateEnvName(t *testing.T) {
	t.Parallel()

	validNames := []string{
		"a",
		"my-env",
		"prod-env-01",
		strings.Repeat("a", 253),
	}
	for _, name := range validNames {
		t.Run("valid_"+name, func(t *testing.T) {
			if err := ValidateEnvName(name); err != nil {
				t.Fatalf("expected %q to be valid, got error: %v", name, err)
			}
		})
	}

	invalidNames := []string{
		"",
		"My-Env",
		"-starts-with-hyphen",
		"ends-with-hyphen-",
		"has space",
		"中文环境",
		strings.Repeat("a", 254),
	}
	for _, name := range invalidNames {
		t.Run("invalid_"+name, func(t *testing.T) {
			if err := ValidateEnvName(name); err == nil {
				t.Fatalf("expected %q to be invalid", name)
			}
		})
	}
}

func TestFilterValidEnvNames(t *testing.T) {
	t.Parallel()

	filtered := filterValidEnvNames([]string{
		"good-env",
		"坏环境",
		"another-good-env",
		"Bad-Env",
	})

	if len(filtered) != 2 {
		t.Fatalf("expected 2 valid names, got %d: %v", len(filtered), filtered)
	}
	if filtered[0] != "good-env" || filtered[1] != "another-good-env" {
		t.Fatalf("unexpected filtered names: %v", filtered)
	}
}
