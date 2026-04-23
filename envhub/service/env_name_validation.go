package service

import (
	"fmt"
	"regexp"
)

const (
	maxEnvNameLength = 253
	envNamePattern   = `^[a-z0-9]([a-z0-9-]{0,251}[a-z0-9])?$`
)

var envNameRegexp = regexp.MustCompile(envNamePattern)

// ValidateEnvName validates environment names against the same constraints used by the CLI scaffold.
func ValidateEnvName(name string) error {
	if name == "" {
		return fmt.Errorf("environment name cannot be empty")
	}
	if len(name) > maxEnvNameLength {
		return fmt.Errorf("environment name is too long (max %d characters, got %d)", maxEnvNameLength, len(name))
	}
	if !envNameRegexp.MatchString(name) {
		return fmt.Errorf("environment name must contain only lowercase letters, numbers, and hyphens (-), and must start and end with a lowercase letter or number")
	}
	return nil
}

func IsValidEnvName(name string) bool {
	return ValidateEnvName(name) == nil
}

func filterValidEnvNames(names []string) []string {
	filtered := make([]string, 0, len(names))
	for _, name := range names {
		if IsValidEnvName(name) {
			filtered = append(filtered, name)
		}
	}
	return filtered
}
