package controller

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"pilot/internal/ai/chat"
	"pilot/internal/knowledge"
	"pilot/internal/memory"
	"pilot/pkg/types"
)

type stubProvider struct {
	answer       string
	err          error
	lastMessages []chat.Message
}

func (s *stubProvider) Generate(_ context.Context, messages []chat.Message) (string, error) {
	s.lastMessages = append([]chat.Message(nil), messages...)
	return s.answer, s.err
}

type stubShortTerm struct {
	messages []types.ChatMessage
	saved    []types.ChatMessage
	getErr   error
	cleared  bool
}

func (s *stubShortTerm) SaveMessage(_ context.Context, _, _ string, message types.ChatMessage) error {
	s.saved = append(s.saved, message)
	return nil
}
func (s *stubShortTerm) GetMessages(context.Context, string, string) ([]types.ChatMessage, error) {
	return append([]types.ChatMessage(nil), s.messages...), s.getErr
}
func (s *stubShortTerm) ClearMemory(context.Context, string, string) error {
	s.cleared = true
	return nil
}

type stubHistory struct {
	messages []memory.ConversationHistory
	saved    []memory.ConversationHistory
	cleared  bool
}

type stubRetriever struct {
	results []knowledge.SearchResult
	err     error
}

func (s *stubRetriever) Search(context.Context, string, int) ([]knowledge.SearchResult, error) {
	return s.results, s.err
}

func (s *stubHistory) SaveMessage(_ context.Context, userID, sessionID, role, content string) error {
	s.saved = append(s.saved, memory.ConversationHistory{UserID: userID, SessionID: sessionID, Role: role, Content: content})
	return nil
}
func (s *stubHistory) GetSessionHistory(context.Context, string, string, int) ([]memory.ConversationHistory, error) {
	return append([]memory.ConversationHistory(nil), s.messages...), nil
}
func (s *stubHistory) DeleteSessionHistory(context.Context, string, string) error {
	s.cleared = true
	return nil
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
	if len(provider.lastMessages) != 1 || provider.lastMessages[0].Content != "investigate" {
		t.Fatalf("provider messages = %+v", provider.lastMessages)
	}
}

func TestChatLoadsContextAndPersistsTurn(t *testing.T) {
	provider := &stubProvider{answer: "answer"}
	shortTerm := &stubShortTerm{messages: []types.ChatMessage{{Role: "assistant", Content: "prior", Timestamp: time.Now()}}}
	history := &stubHistory{}
	recorder := performChatRequestWithStores(t, provider, shortTerm, history, `{"user_id":"u","session_id":"s","query":"next"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %q", recorder.Code, recorder.Body.String())
	}
	if len(provider.lastMessages) != 2 || provider.lastMessages[0].Content != "prior" || provider.lastMessages[1].Content != "next" {
		t.Fatalf("provider messages = %+v", provider.lastMessages)
	}
	if len(shortTerm.saved) != 2 || len(history.saved) != 2 {
		t.Fatalf("short saved = %d, history saved = %d", len(shortTerm.saved), len(history.saved))
	}
}

func TestChatInjectsRetrievedKnowledge(t *testing.T) {
	provider := &stubProvider{answer: "answer"}
	retriever := &stubRetriever{results: []knowledge.SearchResult{{Document: knowledge.Document{
		Title: "API 延迟手册", Source: "runbook", Content: "先检查错误率和下游耗时。",
	}}}}
	recorder := performChatRequestWithDependencies(t, provider, nil, nil, retriever,
		`{"user_id":"u","session_id":"s","query":"如何排查延迟"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %q", recorder.Code, recorder.Body.String())
	}
	if len(provider.lastMessages) != 2 || provider.lastMessages[0].Role != chat.RoleSystem ||
		!strings.Contains(provider.lastMessages[0].Content, "API 延迟手册") {
		t.Fatalf("provider messages = %+v", provider.lastMessages)
	}
}

func TestChatFailsWhenContextStoreIsUnavailable(t *testing.T) {
	provider := &stubProvider{answer: "unused"}
	recorder := performChatRequestWithStores(t, provider, &stubShortTerm{getErr: errors.New("redis down")}, nil,
		`{"user_id":"u","session_id":"s","query":"q"}`)
	if recorder.Code != http.StatusServiceUnavailable || !strings.Contains(recorder.Body.String(), "DEPENDENCY_UNAVAILABLE") {
		t.Fatalf("status = %d, body = %q", recorder.Code, recorder.Body.String())
	}
}

func TestChatRejectsUnknownJSONField(t *testing.T) {
	recorder := performChatRequest(t, &stubProvider{}, `{"user_id":"u","session_id":"s","query":"q","extra":true}`)
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "INVALID_ARGUMENT") {
		t.Fatalf("status = %d, body = %q", recorder.Code, recorder.Body.String())
	}
}

func TestChatRejectsUnsafeIdentifiers(t *testing.T) {
	recorder := performChatRequest(t, &stubProvider{}, `{"user_id":"u:other","session_id":"s","query":"q"}`)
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

func TestGetAndClearHistory(t *testing.T) {
	shortTerm := &stubShortTerm{}
	history := &stubHistory{messages: []memory.ConversationHistory{{Role: "assistant", Content: "stored answer"}}}
	controller := NewChatController(&stubProvider{}, shortTerm, history, nil, 0)
	gin.SetMode(gin.ReleaseMode)
	router := gin.New()
	router.GET("/api/v1/chat/history", controller.GetHistory)
	router.DELETE("/api/v1/chat/history", controller.ClearHistory)

	getRecorder := httptest.NewRecorder()
	getRequest := httptest.NewRequest(http.MethodGet, "/api/v1/chat/history?user_id=u&session_id=s", nil)
	router.ServeHTTP(getRecorder, getRequest)
	if getRecorder.Code != http.StatusOK || !strings.Contains(getRecorder.Body.String(), "stored answer") {
		t.Fatalf("GET status = %d, body = %q", getRecorder.Code, getRecorder.Body.String())
	}

	deleteRecorder := httptest.NewRecorder()
	deleteRequest := httptest.NewRequest(http.MethodDelete, "/api/v1/chat/history?user_id=u&session_id=s", nil)
	router.ServeHTTP(deleteRecorder, deleteRequest)
	if deleteRecorder.Code != http.StatusOK || !shortTerm.cleared || !history.cleared {
		t.Fatalf("DELETE status = %d, short cleared = %v, history cleared = %v", deleteRecorder.Code, shortTerm.cleared, history.cleared)
	}
}

func performChatRequest(t *testing.T, provider *stubProvider, body string) *httptest.ResponseRecorder {
	return performChatRequestWithStores(t, provider, nil, nil, body)
}

func performChatRequestWithStores(t *testing.T, provider *stubProvider, shortTerm ShortTermStore, history HistoryStore, body string) *httptest.ResponseRecorder {
	return performChatRequestWithDependencies(t, provider, shortTerm, history, nil, body)
}

func performChatRequestWithDependencies(t *testing.T, provider *stubProvider, shortTerm ShortTermStore, history HistoryStore, retriever KnowledgeRetriever, body string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.ReleaseMode)
	router := gin.New()
	router.POST("/api/v1/chat", NewChatController(provider, shortTerm, history, retriever, 0).Chat)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/v1/chat", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(recorder, request)
	return recorder
}
