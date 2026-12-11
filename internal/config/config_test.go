package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadStrictConfig(t *testing.T) {
	path := writeConfig(t, "server:\n  address: ${TEST_ADDRESS}\n  env: test\nagent:\n  timeout: 30\n")
	t.Setenv("TEST_ADDRESS", ":9090")

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Server.Address != ":9090" || cfg.Server.Env != "test" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestLoadRejectsUnknownField(t *testing.T) {
	path := writeConfig(t, "server:\n  address: :8080\n  env: test\n  typo: true\nagent:\n  timeout: 30\n")

	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "field typo not found") {
		t.Fatalf("Load() error = %v, want unknown-field error", err)
	}
}

func TestLoadRequiresAddress(t *testing.T) {
	path := writeConfig(t, "server:\n  env: test\nagent:\n  timeout: 30\n")

	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "server.address is required") {
		t.Fatalf("Load() error = %v, want missing-address error", err)
	}
}

func TestLoadRequiresPositiveAgentTimeout(t *testing.T) {
	path := writeConfig(t, "server:\n  address: :8080\n  env: test\nagent:\n  timeout: 0\n")

	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "agent.timeout must be greater than zero") {
		t.Fatalf("Load() error = %v, want invalid-timeout error", err)
	}
}

func TestResolvePathPrecedence(t *testing.T) {
	t.Setenv("PILOT_CONFIG", "from-env.yaml")
	if got := ResolvePath("from-flag.yaml"); got != "from-flag.yaml" {
		t.Fatalf("flag path = %q", got)
	}
	if got := ResolvePath(""); got != "from-env.yaml" {
		t.Fatalf("environment path = %q", got)
	}
	t.Setenv("PILOT_CONFIG", "")
	if got := ResolvePath(""); got != DefaultPath {
		t.Fatalf("default path = %q", got)
	}
}

func writeConfig(t *testing.T, contents string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pilot.yaml")
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}
