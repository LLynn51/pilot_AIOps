package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

const DefaultPath = "manifest/config/config.yaml"

// Config is the complete application configuration currently supported.
// yaml.Decoder.KnownFields makes this structure the source of truth.
type Config struct {
	Server ServerConfig `yaml:"server"`
	LLM    LLMConfig    `yaml:"llm"`
	Agent  AgentConfig  `yaml:"agent"`
}

type ServerConfig struct {
	Address string `yaml:"address"`
	Env     string `yaml:"env"`
}

type LLMConfig struct {
	MainModel ModelConfig `yaml:"main_model"`
}

type ModelConfig struct {
	APIKey      string  `yaml:"api_key"`
	BaseURL     string  `yaml:"base_url"`
	Model       string  `yaml:"model"`
	Temperature float64 `yaml:"temperature"`
	MaxTokens   int     `yaml:"max_tokens"`
}

type AgentConfig struct {
	TimeoutSeconds int `yaml:"timeout"`
}

// ResolvePath applies command line, environment variable, then default precedence.
func ResolvePath(flagPath string) string {
	if path := strings.TrimSpace(flagPath); path != "" {
		return path
	}
	if path := strings.TrimSpace(os.Getenv("PILOT_CONFIG")); path != "" {
		return path
	}
	return DefaultPath
}

// Load reads one strict YAML document and expands ${ENV_VAR} references.
func Load(path string) (*Config, error) {
	contents, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}

	decoder := yaml.NewDecoder(strings.NewReader(os.ExpandEnv(string(contents))))
	decoder.KnownFields(true)

	var cfg Config
	if err := decoder.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, fmt.Errorf("decode %s: multiple YAML documents are not allowed", path)
		}
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}

	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("validate %s: %w", path, err)
	}
	return &cfg, nil
}

func (c Config) validate() error {
	if strings.TrimSpace(c.Server.Address) == "" {
		return errors.New("server.address is required")
	}
	if strings.TrimSpace(c.Server.Env) == "" {
		return errors.New("server.env is required")
	}
	if c.Agent.TimeoutSeconds <= 0 {
		return errors.New("agent.timeout must be greater than zero")
	}
	return nil
}
