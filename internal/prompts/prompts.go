package prompts

import (
	"bytes"
	_ "embed"
	"errors"
	"gopkg.in/yaml.v3"
	"io"
	"os"
	"strings"
)

//go:embed prompts.yaml
var defaults []byte

type Catalog struct {
	AgentSystem    string `yaml:"agent_system"`
	ModelSystem    string `yaml:"model_system"`
	RerankerSystem string `yaml:"reranker_system"`
}

func Load(path string) (*Catalog, error) {
	body := defaults
	if path != "" {
		var err error
		body, err = os.ReadFile(path)
		if err != nil {
			return nil, err
		}
	}
	if len(body) > 64<<10 {
		return nil, errors.New("prompt catalog exceeds budget")
	}
	d := yaml.NewDecoder(bytes.NewReader(body))
	d.KnownFields(true)
	var c Catalog
	if err := d.Decode(&c); err != nil {
		return nil, err
	}
	var extra any
	if err := d.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, errors.New("prompt catalog must be one YAML document")
	}
	for _, text := range []string{c.AgentSystem, c.ModelSystem, c.RerankerSystem} {
		if strings.TrimSpace(text) == "" {
			return nil, errors.New("all catalog prompts are required")
		}
	}
	return &c, nil
}
