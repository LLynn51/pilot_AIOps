package models

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/cloudwego/eino-ext/components/model/openai"
	"github.com/cloudwego/eino/schema"

	"pilot/internal/ai/chat"
	"pilot/internal/config"
)

const systemPrompt = `你是 Pilot AI 运维助手。请基于用户提供的信息进行清晰、谨慎的分析。
当前尚未接入监控工具和知识库，不要声称已经查询了指标、日志、链路或内部文档；缺少证据时应明确说明。`

// ChatModel adapts Eino's OpenAI-compatible model to the application's
// synchronous chat.Provider contract.
type ChatModel struct {
	model *openai.ChatModel
}

func NewChatModel(ctx context.Context, cfg config.ModelConfig) (*ChatModel, error) {
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, errors.New("llm.main_model.api_key is required (set DASHSCOPE_API_KEY)")
	}
	if strings.TrimSpace(cfg.BaseURL) == "" {
		return nil, errors.New("llm.main_model.base_url is required")
	}
	if strings.TrimSpace(cfg.Model) == "" {
		return nil, errors.New("llm.main_model.model is required")
	}
	if cfg.Temperature < 0 || cfg.Temperature > 2 {
		return nil, errors.New("llm.main_model.temperature must be between 0 and 2")
	}
	if cfg.MaxTokens <= 0 {
		return nil, errors.New("llm.main_model.max_tokens must be greater than zero")
	}

	temperature := float32(cfg.Temperature)
	maxTokens := cfg.MaxTokens
	model, err := openai.NewChatModel(ctx, &openai.ChatModelConfig{
		APIKey:      cfg.APIKey,
		BaseURL:     cfg.BaseURL,
		Model:       cfg.Model,
		Temperature: &temperature,
		MaxTokens:   &maxTokens,
	})
	if err != nil {
		return nil, fmt.Errorf("create Eino chat model: %w", err)
	}
	return &ChatModel{model: model}, nil
}

func (m *ChatModel) Generate(ctx context.Context, messages []chat.Message) (string, error) {
	modelMessages := make([]*schema.Message, 0, len(messages)+1)
	modelMessages = append(modelMessages, schema.SystemMessage(systemPrompt))
	for _, message := range messages {
		content := strings.TrimSpace(message.Content)
		if content == "" {
			continue
		}
		switch message.Role {
		case chat.RoleSystem:
			modelMessages = append(modelMessages, schema.SystemMessage(content))
		case chat.RoleUser:
			modelMessages = append(modelMessages, schema.UserMessage(content))
		case chat.RoleAssistant:
			modelMessages = append(modelMessages, schema.AssistantMessage(content, nil))
		default:
			return "", fmt.Errorf("unsupported chat role %q", message.Role)
		}
	}
	if len(modelMessages) == 1 {
		return "", errors.New("chat messages are empty")
	}

	response, err := m.model.Generate(ctx, modelMessages)
	if err != nil {
		return "", fmt.Errorf("generate model response: %w", err)
	}
	if response == nil || strings.TrimSpace(response.Content) == "" {
		return "", errors.New("model returned an empty response")
	}
	return response.Content, nil
}
