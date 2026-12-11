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
	Server        ServerConfig        `yaml:"server"`
	LLM           LLMConfig           `yaml:"llm"`
	Agent         AgentConfig         `yaml:"agent"`
	Redis         RedisConfig         `yaml:"redis"`
	Database      DatabaseConfig      `yaml:"database"`
	Elasticsearch ElasticsearchConfig `yaml:"elasticsearch"`
	Observability ObservabilityConfig `yaml:"observability"`
}

type ServerConfig struct {
	Address string `yaml:"address"`
	Env     string `yaml:"env"`
}

type LLMConfig struct {
	MainModel      ModelConfig     `yaml:"main_model"`
	EmbeddingModel EmbeddingConfig `yaml:"embedding_model"`
}

type ModelConfig struct {
	APIKey      string  `yaml:"api_key"`
	BaseURL     string  `yaml:"base_url"`
	Model       string  `yaml:"model"`
	Temperature float64 `yaml:"temperature"`
	MaxTokens   int     `yaml:"max_tokens"`
}

type EmbeddingConfig struct {
	APIKey         string `yaml:"api_key"`
	BaseURL        string `yaml:"base_url"`
	Model          string `yaml:"model"`
	Dimensions     int    `yaml:"dimensions"`
	TimeoutSeconds int    `yaml:"timeout"`
}

type AgentConfig struct {
	TimeoutSeconds int `yaml:"timeout"`
	MaxSteps       int `yaml:"max_steps"`
}

type RedisConfig struct {
	Addr     string            `yaml:"addr"`
	Password string            `yaml:"password"`
	DB       int               `yaml:"db"`
	PoolSize int               `yaml:"pool_size"`
	Memory   RedisMemoryConfig `yaml:"memory"`
}

type RedisMemoryConfig struct {
	TTLSeconds  int `yaml:"ttl"`
	MaxMessages int `yaml:"max_messages"`
}

type DatabaseConfig struct {
	Host                   string `yaml:"host"`
	Port                   int    `yaml:"port"`
	User                   string `yaml:"user"`
	Password               string `yaml:"password"`
	Name                   string `yaml:"name"`
	MaxIdleConns           int    `yaml:"max_idle_conns"`
	MaxOpenConns           int    `yaml:"max_open_conns"`
	ConnMaxLifetimeSeconds int    `yaml:"conn_max_lifetime"`
}

type ElasticsearchConfig struct {
	Addresses      []string `yaml:"addresses"`
	Username       string   `yaml:"username"`
	Password       string   `yaml:"password"`
	KnowledgeIndex string   `yaml:"knowledge_index"`
	TimeoutSeconds int      `yaml:"timeout"`
}

type ObservabilityConfig struct {
	ServiceName      string  `yaml:"service_name"`
	MetricsPath      string  `yaml:"metrics_path"`
	OTLPEndpoint     string  `yaml:"otlp_endpoint"`
	OTLPInsecure     bool    `yaml:"otlp_insecure"`
	TraceSampleRatio float64 `yaml:"trace_sample_ratio"`
	RuntimeLogIndex  string  `yaml:"runtime_log_index"`
	LogQueueSize     int     `yaml:"log_queue_size"`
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
	if c.Agent.TimeoutSeconds <= 0 || c.Agent.MaxSteps <= 0 {
		return errors.New("agent timeout and max_steps must be greater than zero")
	}
	if strings.TrimSpace(c.Redis.Addr) == "" || c.Redis.PoolSize <= 0 ||
		c.Redis.Memory.TTLSeconds <= 0 || c.Redis.Memory.MaxMessages <= 0 {
		return errors.New("redis configuration is invalid")
	}
	if strings.TrimSpace(c.Database.Host) == "" || c.Database.Port <= 0 ||
		strings.TrimSpace(c.Database.User) == "" || strings.TrimSpace(c.Database.Name) == "" ||
		c.Database.MaxIdleConns < 0 || c.Database.MaxOpenConns <= 0 ||
		c.Database.ConnMaxLifetimeSeconds <= 0 {
		return errors.New("database configuration is invalid")
	}
	if len(c.Elasticsearch.Addresses) == 0 || strings.TrimSpace(c.Elasticsearch.Addresses[0]) == "" ||
		strings.TrimSpace(c.Elasticsearch.KnowledgeIndex) == "" || c.Elasticsearch.TimeoutSeconds <= 0 {
		return errors.New("elasticsearch configuration is invalid")
	}
	if strings.TrimSpace(c.Observability.ServiceName) == "" ||
		!strings.HasPrefix(c.Observability.MetricsPath, "/") ||
		strings.TrimSpace(c.Observability.OTLPEndpoint) == "" ||
		c.Observability.TraceSampleRatio < 0 || c.Observability.TraceSampleRatio > 1 ||
		strings.TrimSpace(c.Observability.RuntimeLogIndex) == "" || c.Observability.LogQueueSize <= 0 {
		return errors.New("observability configuration is invalid")
	}
	return nil
}
