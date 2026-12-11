package controller

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

type stubProvider struct {
	answer    string
	err       error
	lastQuery string
}

func (s *stubProvider) Generate(_ context.Context, query string) (string, error) {
	s.lastQuery = query
	return s.answer, s.err
}

func TestChatReturnsProviderAnswer(t *testing.T) {
	provider := &stubProvider{answer: "check the error rate first"}
	recorder := performChatRequest(t, provider, `{"user_id":"user-1","session_id":"session-1","query":" investigate "}`)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
	}
	var body struct {
		Success bool   `json:"success"`
		Code    string `json:"code"`
		Data    string `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !body.Success || body.Code != "OK" || body.Data != provider.answer {
		t.Fatalf("unexpected response: %+v", body)
	}
	if provider.lastQuery != "investigate" {
		t.Fatalf("provider query = %q", provider.lastQuery)
	}
}

func TestChatRejectsUnknownJSONField(t *testing.T) {
	recorder := performChatRequest(t, &stubProvider{}, `{"user_id":"u","session_id":"s","query":"q","extra":true}`)
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "INVALID_ARGUMENT") {
		t.Fatalf("status = %d, body = %q", recorder.Code, recorder.Body.String())
	}
}

func TestChatMapsProviderFailureToPublicUpstreamError(t *testing.T) {
	provider := &stubProvider{err: errors.New("secret upstream detail")}
	recorder := performChatRequest(t, provider, `{"user_id":"u","session_id":"s","query":"q"}`)
	if recorder.Code != http.StatusBadGateway || !strings.Contains(recorder.Body.String(), "UPSTREAM_ERROR") {
		t.Fatalf("status = %d, body = %q", recorder.Code, recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), "secret upstream detail") {
		t.Fatal("response exposed the upstream error")
	}
}

func performChatRequest(t *testing.T, provider *stubProvider, body string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.ReleaseMode)
	router := gin.New()
	router.POST("/api/v1/chat", NewChatController(provider, 0).Chat)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/chat", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(recorder, request)
	return recorder
}
