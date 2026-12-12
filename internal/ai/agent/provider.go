package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/cloudwego/eino/components/model"
	componenttool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	flowagent "github.com/cloudwego/eino/flow/agent"
	"github.com/cloudwego/eino/flow/agent/react"
	"github.com/cloudwego/eino/schema"

	"pilot/internal/ai/chat"
	"pilot/internal/prompts"
)

type messageAgent interface {
	Generate(ctx context.Context, input []*schema.Message, opts ...flowagent.AgentOption) (*schema.Message, error)
}

type Provider struct {
	agent messageAgent
}

func New(ctx context.Context, chatModel model.ToolCallingChatModel, tools []componenttool.BaseTool, maxSteps int, promptOverrides ...string) (*Provider, error) {
	catalog, err := prompts.Load("")
	if err != nil {
		return nil, err
	}
	systemPrompt := catalog.AgentSystem
	if len(promptOverrides) > 0 {
		systemPrompt = strings.TrimSpace(promptOverrides[0])
		if systemPrompt == "" {
			return nil, errors.New("agent prompt is empty")
		}
	}
	if chatModel == nil {
		return nil, errors.New("agent chat model is required")
	}
	if len(tools) == 0 {
		return nil, errors.New("agent tools are required")
	}
	if maxSteps <= 0 {
		return nil, errors.New("agent max steps must be greater than zero")
	}
	runner, err := react.NewAgent(ctx, &react.AgentConfig{
		ToolCallingModel: chatModel,
		ToolsConfig: compose.ToolsNodeConfig{
			Tools: tools, ToolCallMiddlewares: []compose.ToolMiddleware{toolObservationMiddleware()},
		},
		MaxStep: maxSteps,
		MessageModifier: func(_ context.Context, messages []*schema.Message) []*schema.Message {
			result := make([]*schema.Message, 0, len(messages)+1)
			result = append(result, schema.SystemMessage(systemPrompt))
			return append(result, messages...)
		},
	})
	if err != nil {
		return nil, fmt.Errorf("create Eino ReAct agent: %w", err)
	}
	return &Provider{agent: runner}, nil
}

func (p *Provider) Generate(ctx context.Context, messages []chat.Message) (string, error) {
	input := make([]*schema.Message, 0, len(messages))
	for _, message := range messages {
		content := strings.TrimSpace(message.Content)
		if content == "" {
			continue
		}
		switch message.Role {
		case chat.RoleSystem:
			input = append(input, schema.SystemMessage(content))
		case chat.RoleUser:
			input = append(input, schema.UserMessage(content))
		case chat.RoleAssistant:
			input = append(input, schema.AssistantMessage(content, nil))
		default:
			return "", fmt.Errorf("unsupported chat role %q", message.Role)
		}
	}
	if len(input) == 0 {
		return "", errors.New("agent messages are empty")
	}
	response, err := p.agent.Generate(ctx, input)
	if err != nil {
		return "", fmt.Errorf("run Eino ReAct agent: %w", err)
	}
	if response == nil || strings.TrimSpace(response.Content) == "" {
		return "", errors.New("agent returned an empty response")
	}
	return response.Content, nil
}
