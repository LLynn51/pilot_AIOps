package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"pilot/internal/health"
)

func TestLive(t *testing.T) {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/health/live", nil)

	newTestRouter().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
	}

	var body struct {
		Success bool       `json:"success"`
		Code    string     `json:"code"`
		Message string     `json:"message"`
		Data    liveStatus `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !body.Success || body.Code != "OK" || body.Data.Status != "ok" {
		t.Fatalf("unexpected response: %+v", body)
	}
}

func TestReady(t *testing.T) {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/health/ready", nil)

	newTestRouter().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
	}
}

func TestReadyReturnsStableErrorWhenDependencyFails(t *testing.T) {
	checker := health.NewChecker("pilot-api", health.Dependency{
		Name: "database",
		Check: func(_ context.Context) error {
			return errors.New("private connection failure")
		},
	})
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/health/ready", nil)

	NewRouter(checker, ChatRoutes{}, KnowledgeRoutes{}, ObservabilityRoutes{}).ServeHTTP(recorder, request)

	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusServiceUnavailable)
	}
	var body Envelope
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Success || body.Code != "DEPENDENCY_UNAVAILABLE" {
		t.Fatalf("unexpected response: %+v", body)
	}
	if strings.Contains(recorder.Body.String(), "private connection failure") {
		t.Fatal("response exposed an internal dependency error")
	}
}

func TestUnknownRoute(t *testing.T) {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/unknown", nil)

	newTestRouter().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusNotFound)
	}
	var body Envelope
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Success || body.Code != "NOT_FOUND" {
		t.Fatalf("unexpected response: %+v", body)
	}
}

func TestServesEmbeddedSPA(t *testing.T) {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/", nil)

	newTestRouter().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
	}
	if !strings.Contains(recorder.Body.String(), "<title>Pilot Console</title>") {
		t.Fatal("response does not contain the embedded Pilot page")
	}
}

func TestServesEmbeddedAsset(t *testing.T) {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/app.js", nil)

	newTestRouter().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
	}
	if !strings.Contains(recorder.Body.String(), "loadHealth") {
		t.Fatal("response does not contain the embedded JavaScript")
	}
}

func TestSPAFallbackDoesNotReplaceAPI404(t *testing.T) {
	spaRecorder := httptest.NewRecorder()
	spaRequest := httptest.NewRequest(http.MethodGet, "/workspace/chat", nil)
	spaRequest.Header.Set("Accept", "text/html")
	newTestRouter().ServeHTTP(spaRecorder, spaRequest)
	if spaRecorder.Code != http.StatusOK || !strings.Contains(spaRecorder.Body.String(), "Pilot Console") {
		t.Fatalf("SPA fallback status = %d", spaRecorder.Code)
	}

	apiRecorder := httptest.NewRecorder()
	apiRequest := httptest.NewRequest(http.MethodGet, "/api/v1/missing", nil)
	apiRequest.Header.Set("Accept", "text/html")
	newTestRouter().ServeHTTP(apiRecorder, apiRequest)
	if apiRecorder.Code != http.StatusNotFound || strings.Contains(apiRecorder.Body.String(), "Pilot Console") {
		t.Fatalf("API fallback status = %d, body = %q", apiRecorder.Code, apiRecorder.Body.String())
	}
}

func TestRegistersSynchronousChatRoute(t *testing.T) {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/chat", strings.NewReader(`{}`))
	router := NewRouter(health.NewChecker("pilot-api"), ChatRoutes{Chat: func(c *gin.Context) {
		OK(c, "chat test", "answer")
	}}, KnowledgeRoutes{}, ObservabilityRoutes{})

	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "answer") {
		t.Fatalf("status = %d, body = %q", recorder.Code, recorder.Body.String())
	}
}

func TestRecoveryReturnsStableInternalError(t *testing.T) {
	router := gin.New()
	router.Use(recoveryMiddleware())
	router.GET("/panic", func(*gin.Context) {
		panic("private panic detail")
	})
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/panic", nil)

	router.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
	}
	if strings.Contains(recorder.Body.String(), "private panic detail") {
		t.Fatal("response exposed an internal panic detail")
	}
	var body Envelope
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Success || body.Code != "INTERNAL" {
		t.Fatalf("unexpected response: %+v", body)
	}
}

func newTestRouter() http.Handler {
	return NewRouter(health.NewChecker("pilot-api"), ChatRoutes{}, KnowledgeRoutes{}, ObservabilityRoutes{})
}
