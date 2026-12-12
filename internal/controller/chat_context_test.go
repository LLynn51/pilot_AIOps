package controller

import (
	"errors"
	"net/http"
	"pilot/internal/memory"
	"testing"
)

func TestChatUsesMySQLAfterRedisFailure(t *testing.T) {
	p := &stubProvider{answer: "recovered"}
	h := &stubHistory{messages: []memory.ConversationHistory{{Role: "user", Content: "remember this"}}}
	rec := performChatRequestWithStores(t, p, &stubShortTerm{getErr: errors.New("redis offline")}, h, `{"user_id":"u","session_id":"s","query":"continue"}`)
	if rec.Code != http.StatusOK || len(p.lastMessages) != 2 || p.lastMessages[0].Content != "remember this" || rec.Header().Get("X-Context-Degraded") != "true" {
		t.Fatalf("cold recovery failed: %d %v", rec.Code, p.lastMessages)
	}
}
