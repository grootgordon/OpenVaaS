// Package config loads YAML configuration with environment variable
// expansion. Any ${VAR} or ${VAR:-default} in the file is replaced before
// parsing, which keeps secrets out of the repository.
package config

import (
	"fmt"
	"os"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

var envPattern = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)(:-([^}]*))?\}`)

// ExpandEnv replaces ${VAR} and ${VAR:-default} with environment values.
func ExpandEnv(s string) string {
	return envPattern.ReplaceAllStringFunc(s, func(m string) string {
		parts := envPattern.FindStringSubmatch(m)
		if v, ok := os.LookupEnv(parts[1]); ok && v != "" {
			return v
		}
		return parts[3]
	})
}

// Load reads a YAML file into dst after environment expansion.
func Load(path string, dst any) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	if err := yaml.Unmarshal([]byte(ExpandEnv(string(raw))), dst); err != nil {
		return fmt.Errorf("config: parse %s: %w", path, err)
	}
	return nil
}

// Save writes dst as YAML (used to persist auto-generated development keys).
func Save(path string, src any) error {
	raw, err := yaml.Marshal(src)
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o600)
}

// IsTruthy reports whether an environment variable is set to a true value.
func IsTruthy(name string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}
