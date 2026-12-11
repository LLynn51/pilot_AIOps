package observability

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"pilot/internal/ai/chat"
)

type testProvider struct {
	answer string
	err    error
}

func (p testProvider) Generate(context.Context, []chat.Message) (string, error) {
	return p.answer, p.err
}

func TestHTTPMiddlewareExportsRequestMetrics(t *testing.T) {
	runtime := newMetricsRuntime()
	gin.SetMode(gin.ReleaseMode)
	router := gin.New()
	router.Use(runtime.HTTPMiddleware())
	router.GET("/health", func(c *gin.Context) { c.Status(http.StatusNoContent) })

	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/health", nil))
	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d", response.Code)
	}

	metrics := httptest.NewRecorder()
	runtime.MetricsHandler().ServeHTTP(metrics, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if metrics.Code != http.StatusOK || !strings.Contains(metrics.Body.String(),
		`pilot_http_requests_total{method="GET",route="/health",status="204"} 1`) {
		t.Fatalf("metrics response = %q", metrics.Body.String())
	}
}

func TestChatProviderRecordsOutcome(t *testing.T) {
	runtime := newMetricsRuntime()
	provider := runtime.WrapChatProvider(testProvider{answer: "ok"}, "qwen-plus")
	if answer, err := provider.Generate(context.Background(), []chat.Message{{Role: chat.RoleUser, Content: "hello"}}); err != nil || answer != "ok" {
		t.Fatalf("Generate() = %q, %v", answer, err)
	}
	provider = runtime.WrapChatProvider(testProvider{err: errors.New("upstream")}, "qwen-plus")
	if _, err := provider.Generate(context.Background(), nil); err == nil {
		t.Fatal("Generate() error = nil")
	}

	metrics := httptest.NewRecorder()
	runtime.MetricsHandler().ServeHTTP(metrics, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := metrics.Body.String()
	if !strings.Contains(body, `pilot_chat_requests_total{status="success"} 1`) ||
		!strings.Contains(body, `pilot_chat_requests_total{status="error"} 1`) {
		t.Fatalf("chat metrics = %q", body)
	}
}
