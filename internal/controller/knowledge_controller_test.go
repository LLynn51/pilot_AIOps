package controller

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"pilot/internal/knowledge"
)

type stubKnowledgeStore struct {
	document knowledge.Document
	results  []knowledge.SearchResult
	deleted  bool
}

func (s *stubKnowledgeStore) Upsert(_ context.Context, document knowledge.Document) (knowledge.Document, error) {
	document.ID = "doc-1"
	s.document = document
	return document, nil
}

func (s *stubKnowledgeStore) Search(context.Context, string, int) ([]knowledge.SearchResult, error) {
	return s.results, nil
}

func (s *stubKnowledgeStore) Delete(context.Context, string) (bool, error) {
	return s.deleted, nil
}

func TestKnowledgeEndpoints(t *testing.T) {
	store := &stubKnowledgeStore{results: []knowledge.SearchResult{{Document: knowledge.Document{ID: "doc-1", Title: "手册"}, Score: 1.2}}, deleted: true}
	controller := NewKnowledgeController(store)
	gin.SetMode(gin.ReleaseMode)
	router := gin.New()
	router.POST("/documents", controller.Upsert)
	router.GET("/search", controller.Search)
	router.DELETE("/documents/:id", controller.Delete)

	upsert := httptest.NewRecorder()
	router.ServeHTTP(upsert, httptest.NewRequest(http.MethodPost, "/documents", strings.NewReader(`{"title":"手册","content":"检查错误率"}`)))
	if upsert.Code != http.StatusOK || store.document.Title != "手册" || !strings.Contains(upsert.Body.String(), "doc-1") {
		t.Fatalf("upsert status = %d, body = %q, document = %+v", upsert.Code, upsert.Body.String(), store.document)
	}

	search := httptest.NewRecorder()
	router.ServeHTTP(search, httptest.NewRequest(http.MethodGet, "/search?q=error", nil))
	if search.Code != http.StatusOK || !strings.Contains(search.Body.String(), "doc-1") {
		t.Fatalf("search status = %d, body = %q", search.Code, search.Body.String())
	}

	remove := httptest.NewRecorder()
	router.ServeHTTP(remove, httptest.NewRequest(http.MethodDelete, "/documents/doc-1", nil))
	if remove.Code != http.StatusOK {
		t.Fatalf("delete status = %d, body = %q", remove.Code, remove.Body.String())
	}
}

func TestKnowledgeRejectsInvalidInput(t *testing.T) {
	controller := NewKnowledgeController(&stubKnowledgeStore{})
	gin.SetMode(gin.ReleaseMode)
	router := gin.New()
	router.POST("/documents", controller.Upsert)
	router.GET("/search", controller.Search)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/documents", strings.NewReader(`{"title":"","content":"x"}`)))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("upsert status = %d", recorder.Code)
	}

	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/search?q=", nil))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("search status = %d", recorder.Code)
	}
}
