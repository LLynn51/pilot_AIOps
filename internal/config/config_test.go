package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadStrictConfig(t *testing.T) {
	path := writeConfig(t, withDataConfig("server:\n  address: ${TEST_ADDRESS}\n  env: test\nagent:\n  timeout: 30\n  max_steps: 12\n"))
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
	path := writeConfig(t, withDataConfig("server:\n  address: :8080\n  env: test\n  typo: true\nagent:\n  timeout: 30\n  max_steps: 12\n"))

	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "field typo not found") {
		t.Fatalf("Load() error = %v, want unknown-field error", err)
	}
}

func TestLoadRequiresAddress(t *testing.T) {
	path := writeConfig(t, withDataConfig("server:\n  env: test\nagent:\n  timeout: 30\n  max_steps: 12\n"))

	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "server.address is required") {
		t.Fatalf("Load() error = %v, want missing-address error", err)
	}
}

func TestLoadRequiresPositiveAgentTimeout(t *testing.T) {
	path := writeConfig(t, withDataConfig("server:\n  address: :8080\n  env: test\nagent:\n  timeout: 0\n"))

	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "agent timeout and max_steps must be greater than zero") {
		t.Fatalf("Load() error = %v, want invalid-timeout error", err)
	}
}

func TestLoadRejectsInvalidRedisConfig(t *testing.T) {
	contents := "server:\n  address: :8080\n  env: test\nagent:\n  timeout: 30\n  max_steps: 12\n" +
		"redis:\n  addr: ''\n  pool_size: 10\n  memory:\n    ttl: 60\n    max_messages: 10\n" + validDatabaseYAML
	path := writeConfig(t, contents)
	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "redis configuration is invalid") {
		t.Fatalf("Load() error = %v, want invalid-redis error", err)
	}
}

func TestLoadRejectsInvalidElasticsearchConfig(t *testing.T) {
	contents := "server:\n  address: :8080\n  env: test\nagent:\n  timeout: 30\n  max_steps: 12\n" +
		validRedisYAML + validDatabaseYAML + "elasticsearch:\n  addresses: []\n  knowledge_index: pilot_knowledge\n  timeout: 10\n"
	path := writeConfig(t, contents)
	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "elasticsearch configuration is invalid") {
		t.Fatalf("Load() error = %v, want invalid-elasticsearch error", err)
	}
}

func TestLoadRejectsInvalidObservabilityConfig(t *testing.T) {
	contents := "server:\n  address: :8080\n  env: test\nagent:\n  timeout: 30\n  max_steps: 12\n" +
		validRedisYAML + validDatabaseYAML + validElasticsearchYAML +
		"observability:\n  service_name: pilot-api\n  metrics_path: metrics\n  otlp_endpoint: 127.0.0.1:4318\n  trace_sample_ratio: 1.0\n"
	path := writeConfig(t, contents)
	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "observability configuration is invalid") {
		t.Fatalf("Load() error = %v, want invalid-observability error", err)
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

const validRedisYAML = "redis:\n  addr: 127.0.0.1:6379\n  pool_size: 10\n  memory:\n    ttl: 60\n    max_messages: 10\n"
const validDatabaseYAML = "database:\n  host: 127.0.0.1\n  port: 3306\n  user: root\n  name: pilot\n  max_idle_conns: 2\n  max_open_conns: 5\n  conn_max_lifetime: 60\n"
const validElasticsearchYAML = "elasticsearch:\n  addresses:\n    - http://127.0.0.1:9200\n  knowledge_index: pilot_knowledge\n  timeout: 10\n"
const validObservabilityYAML = "observability:\n  service_name: pilot-api\n  metrics_path: /metrics\n  otlp_endpoint: 127.0.0.1:4318\n  otlp_insecure: true\n  trace_sample_ratio: 1.0\n  runtime_log_index: pilot_runtime_logs\n  log_queue_size: 128\n"

func withDataConfig(contents string) string {
	return contents + validRedisYAML + validDatabaseYAML + validElasticsearchYAML + validObservabilityYAML
}
