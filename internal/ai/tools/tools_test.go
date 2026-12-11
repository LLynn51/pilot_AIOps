package tools

import (
	"context"
	"strings"
	"testing"

	componenttool "github.com/cloudwego/eino/components/tool"

	"pilot/internal/health"
	"pilot/internal/knowledge"
	"pilot/internal/observability"
)

type knowledgeStub struct{}

func (knowledgeStub) Search(context.Context, string, int) ([]knowledge.SearchResult, error) {
	return []knowledge.SearchResult{{Document: knowledge.Document{Title: "延迟手册", Source: "runbook", Content: "检查 P95"}, Score: 2.1}}, nil
}

type logsStub struct{}

func (logsStub) Search(context.Context, string, string, int) ([]observability.LogEntry, error) {
	return []observability.LogEntry{{Level: "ERROR", Message: "timeout", TraceID: "trace-1"}}, nil
}

type healthStub struct{}

func (healthStub) Report(context.Context) health.Report {
	return health.Report{Service: "pilot-api", Status: "ok", Ready: true}
}

func TestToolsInvokeDependencies(t *testing.T) {
	items, err := New(Dependencies{Knowledge: knowledgeStub{}, Logs: logsStub{}, Health: healthStub{}})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if len(items) != 3 {
		t.Fatalf("tool count = %d", len(items))
	}
	results := make(map[string]string)
	for _, item := range items {
		info, err := item.Info(context.Background())
		if err != nil {
			t.Fatalf("Info() error = %v", err)
		}
		invokable, ok := item.(componenttool.InvokableTool)
		if !ok {
			t.Fatalf("tool %s is not invokable", info.Name)
		}
		arguments := `{}`
		if info.Name == "search_knowledge" {
			arguments = `{"query":"延迟"}`
		}
		output, err := invokable.InvokableRun(context.Background(), arguments)
		if err != nil {
			t.Fatalf("tool %s error = %v", info.Name, err)
		}
		results[info.Name] = output
	}
	if !strings.Contains(results["search_knowledge"], "延迟手册") ||
		!strings.Contains(results["search_runtime_logs"], "trace-1") ||
		!strings.Contains(results["check_service_health"], `"ready":true`) {
		t.Fatalf("tool results = %+v", results)
	}
}

func TestNewRequiresDependencies(t *testing.T) {
	if _, err := New(Dependencies{}); err == nil {
		t.Fatal("New() error = nil")
	}
}
