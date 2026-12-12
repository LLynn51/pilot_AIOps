package config

import (
	"errors"
	"fmt"
	"io"
	"net/url"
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
	RAG           RAGConfig           `yaml:"rag"`
	Prompts       struct {
		Path string `yaml:"path"`
	} `yaml:"prompts"`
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

type RAGConfig struct {
	RerankTimeoutSeconds int    `yaml:"rerank_timeout"`
	ChunkSize            int    `yaml:"chunk_size"`
	ChunkOverlap         int    `yaml:"chunk_overlap"`
	CandidateMultiplier  int    `yaml:"candidate_multiplier"`
	MaxChunksPerDoc      int    `yaml:"max_chunks_per_doc"`
	RerankerMode         string `yaml:"reranker_mode"`
}

func DefaultRAG() RAGConfig {
	return RAGConfig{ChunkSize: 800, ChunkOverlap: 120, CandidateMultiplier: 3, MaxChunksPerDoc: 2, RerankerMode: "lexical", RerankTimeoutSeconds: 60}
}

func (c RAGConfig) Validate() error {
	if c.RerankTimeoutSeconds < 1 || c.RerankTimeoutSeconds > 120 {
		return errors.New("rag.rerank_timeout must be 1-120 seconds")
	}
	if c.ChunkSize < 64 || c.ChunkSize > 5000 || c.ChunkOverlap < 0 || c.ChunkOverlap >= c.ChunkSize || c.CandidateMultiplier < 1 || c.CandidateMultiplier > 10 || c.MaxChunksPerDoc < 1 || c.MaxChunksPerDoc > 50 {
		return errors.New("invalid rag budgets")
	}
	if c.RerankerMode != "lexical" && c.RerankerMode != "model" {
		return errors.New("rag.reranker_mode must be lexical or model")
	}
	return nil
}

type RedisConfig struct {
	Addr     string            `yaml:"addr"`
	Password string            `yaml:"password"`
	DB       int               `yaml:"db"`
	PoolSize int               `yaml:"pool_size"`
	Memory   RedisMemoryConfig `yaml:"memory"`
}

type RedisMemoryConfig struct {
	SummaryRunes int `yaml:"summary_runes"`
	TTLSeconds   int `yaml:"ttl"`
	MaxMessages  int `yaml:"max_messages"`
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
	PrometheusURL       string  `yaml:"prometheus_url"`
	JaegerURL           string  `yaml:"jaeger_url"`
	QueryTimeoutSeconds int     `yaml:"query_timeout"`
	ServiceName         string  `yaml:"service_name"`
	MetricsPath         string  `yaml:"metrics_path"`
	OTLPEndpoint        string  `yaml:"otlp_endpoint"`
	OTLPInsecure        bool    `yaml:"otlp_insecure"`
	TraceSampleRatio    float64 `yaml:"trace_sample_ratio"`
	RuntimeLogIndex     string  `yaml:"runtime_log_index"`
	LogQueueSize        int     `yaml:"log_queue_size"`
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
	cfg.RAG = DefaultRAG()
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

	if cfg.Observability.PrometheusURL == "" {
		cfg.Observability.PrometheusURL = "http://127.0.0.1:9090"
	}
	if cfg.Observability.JaegerURL == "" {
		cfg.Observability.JaegerURL = "http://127.0.0.1:16686"
	}
	if cfg.Observability.QueryTimeoutSeconds == 0 {
		cfg.Observability.QueryTimeoutSeconds = 10
	}
	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("validate %s: %w", path, err)
	}
	return &cfg, nil
}

func (c Config) validate() error {
	if err := c.RAG.Validate(); err != nil {
		return err
	}
	for _, endpoint := range []string{c.Observability.PrometheusURL, c.Observability.JaegerURL} {
		parsed, err := url.Parse(endpoint)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return errors.New("invalid observability query URL")
		}
	}
	if c.Observability.QueryTimeoutSeconds < 1 || c.Observability.QueryTimeoutSeconds > 120 {
		return errors.New("invalid observability query timeout")
	}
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
	if c.Redis.Memory.SummaryRunes < 0 || c.Redis.Memory.SummaryRunes > 10000 {
		return errors.New("redis.memory.summary_runes must be 0-10000 (0 defaults to 3000)")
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
