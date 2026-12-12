package observability

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	componenttool "github.com/cloudwego/eino/components/tool"
	toolutils "github.com/cloudwego/eino/components/tool/utils"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"pilot/internal/ai/agent"
	"pilot/internal/ai/chat"
	"pilot/internal/ai/models"
	"pilot/internal/config"
)

func TestActualModelAndToolMetricsWithoutContentCapture(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		message := `{"role":"assistant","content":"answer-private-marker"}`
		finish := "stop"
		if calls.Add(1) == 1 {
			message = `{"role":"assistant","content":"","tool_calls":[{"id":"c1","type":"function","function":{"name":"echo","arguments":"{\"text\":\"tool-private-marker\"}"}}]}`
			finish = "tool_calls"
		}
		fmt.Fprintf(w, `{"id":"response","object":"chat.completion","model":"test-model","choices":[{"index":0,"message":%s,"finish_reason":"%s"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`, message, finish)
	}))
	defer server.Close()
	previous := otel.GetTracerProvider()
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	otel.SetTracerProvider(provider)
	defer otel.SetTracerProvider(previous)
	defer provider.Shutdown(context.Background())
	runtime := newMetricsRuntime()
	runtime.InstallEinoCallbacks()
	model, err := models.NewChatModel(context.Background(), config.ModelConfig{APIKey: "test", BaseURL: server.URL, Model: "test-model", MaxTokens: 100})
	if err != nil {
		t.Fatal(err)
	}
	echo, err := toolutils.InferTool("echo", "echo", func(_ context.Context, input struct {
		Text string `json:"text"`
	}) (string, error) {
		return input.Text, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	runner, err := agent.New(context.Background(), model.ToolCallingModel(), []componenttool.BaseTool{echo}, 8)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = runner.Generate(context.Background(), []chat.Message{{Role: chat.RoleUser, Content: "query-private-marker"}}); err != nil {
		t.Fatal(err)
	}
	runtime.RecordEmbedding("embed", time.Millisecond, nil)
	runtime.RecordRAG("degraded", time.Millisecond, 2)
	families, err := runtime.registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	totals := map[string]float64{}
	for _, family := range families {
		for _, metric := range family.Metric {
			if metric.Counter != nil {
				totals[family.GetName()] += metric.Counter.GetValue()
			}
		}
	}
	if totals["pilot_llm_requests_total"] != 2 || totals["pilot_tool_calls_total"] != 1 || totals["pilot_llm_tokens_total"] != 30 || totals["pilot_embedding_requests_total"] != 1 || totals["pilot_rag_requests_total"] != 1 {
		t.Fatalf("per-call counters %+v", totals)
	}
	for _, span := range exporter.GetSpans() {
		encoded := fmt.Sprint(span.Attributes, span.Events)
		if strings.Contains(encoded, "private-marker") {
			t.Fatal("content leaked into spans")
		}
	}
}

func TestRuntimeLogQueueCanCloseWhileRequestsFinish(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusCreated) }))
	defer server.Close()
	store := &LogStore{baseURL: server.URL, index: "logs", client: server.Client()}
	core := newLogCore(store, 32)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for range 500 {
				core.enqueue(LogEntry{Message: "shutdown"})
			}
		}()
	}
	close(start)
	_ = core.close(context.Background())
	wg.Wait()
	core.enqueue(LogEntry{Message: "after close"})
}
