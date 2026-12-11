package agent

import (
	"context"
	"errors"
	"testing"

	"github.com/cloudwego/eino/components/model"
	componenttool "github.com/cloudwego/eino/components/tool"
	toolutils "github.com/cloudwego/eino/components/tool/utils"
	"github.com/cloudwego/eino/schema"

	"pilot/internal/ai/chat"
)

type fakeToolCallingModel struct {
	tools []*schema.ToolInfo
	calls int
}

func (f *fakeToolCallingModel) Generate(_ context.Context, input []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	if len(input) == 0 || input[0].Role != schema.System {
		return nil, errors.New("system prompt missing")
	}
	f.calls++
	if f.calls == 1 {
		if len(f.tools) != 1 || f.tools[0].Name != "echo" {
			return nil, errors.New("tools were not bound")
		}
		return schema.AssistantMessage("", []schema.ToolCall{{
			ID: "call-1", Function: schema.FunctionCall{Name: "echo", Arguments: `{"text":"from tool"}`},
		}}), nil
	}
	if input[len(input)-1].Role != schema.Tool || input[len(input)-1].Content != "from tool" {
		return nil, errors.New("tool result missing")
	}
	return schema.AssistantMessage("agent answer", nil), nil
}

func (f *fakeToolCallingModel) Stream(context.Context, []*schema.Message, ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	return nil, errors.New("stream is not used")
}

func (f *fakeToolCallingModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	clone := *f
	clone.tools = tools
	return &clone, nil
}

func TestProviderRunsEinoAgent(t *testing.T) {
	echo, err := toolutils.InferTool("echo", "echo text", func(_ context.Context, input struct {
		Text string `json:"text" jsonschema:"required"`
	}) (string, error) {
		return input.Text, nil
	})
	if err != nil {
		t.Fatalf("InferTool() error = %v", err)
	}
	provider, err := New(context.Background(), &fakeToolCallingModel{}, []componenttool.BaseTool{echo}, 8)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	answer, err := provider.Generate(context.Background(), []chat.Message{{Role: chat.RoleUser, Content: "hello"}})
	if err != nil || answer != "agent answer" {
		t.Fatalf("Generate() = %q, %v", answer, err)
	}
}

func TestProviderRejectsUnknownRole(t *testing.T) {
	provider := &Provider{agent: nil}
	if _, err := provider.Generate(context.Background(), []chat.Message{{Role: "tool", Content: "x"}}); err == nil {
		t.Fatal("Generate() error = nil")
	}
}
