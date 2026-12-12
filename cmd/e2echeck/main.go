// e2echeck validates real writes in an isolated test session. It requires live dependencies.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"pilot/internal/config"
	"pilot/internal/knowledge"
	"pilot/internal/memory"
	"pilot/internal/observability"
	"pilot/pkg/envloader"
	redisclient "pilot/pkg/redis"
)

var client = &http.Client{Timeout: 150 * time.Second}

func main() {
	configPath := flag.String("config", "", "Pilot configuration")
	base := flag.String("base-url", "http://127.0.0.1:8080", "isolated Pilot URL")
	prometheusURL := flag.String("prometheus", "http://prometheus:9090", "Prometheus URL")
	jaegerURL := flag.String("jaeger", "http://jaeger:16686", "Jaeger URL")
	flag.Parse()
	if err := envloader.Load(); err != nil {
		fmt.Fprintln(os.Stderr, "E2E: environment load failed")
		os.Exit(1)
	}
	cfg, err := config.Load(config.ResolvePath(*configPath))
	if err == nil {
		err = verify(cfg, strings.TrimRight(*base, "/"), *prometheusURL, *jaegerURL)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "E2E failed:", err)
		os.Exit(1)
	}
	fmt.Println("E2E passed: readiness, exact knowledge hit, Chat, Redis, MySQL, logs, Prometheus scrape, Jaeger trace")
}

func api(method, endpoint string, input, output any) (string, error) {
	var body io.Reader
	if input != nil {
		b, err := json.Marshal(input)
		if err != nil {
			return "", err
		}
		body = strings.NewReader(string(b))
	}
	req, err := http.NewRequest(method, endpoint, body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", errors.New("HTTP connection failed")
	}
	defer resp.Body.Close()
	var envelope struct {
		Success bool            `json:"success"`
		Code    string          `json:"code"`
		Data    json.RawMessage `json:"data"`
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&envelope); err != nil {
		return "", errors.New("invalid API envelope")
	}
	if resp.StatusCode != 200 || !envelope.Success || envelope.Code != "OK" {
		return "", fmt.Errorf("API status %d, code %s", resp.StatusCode, envelope.Code)
	}
	if output != nil {
		if err = json.Unmarshal(envelope.Data, output); err != nil {
			return "", err
		}
	}
	return resp.Header.Get("X-Trace-ID"), nil
}

func eventually(check func() bool) bool {
	deadline := time.Now().Add(45 * time.Second)
	for {
		if check() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(time.Second)
	}
}

func verify(cfg *config.Config, base, prom, jaeger string) error {
	var ready struct {
		Ready bool `json:"ready"`
	}
	if _, err := api("GET", base+"/api/v1/health/ready", nil, &ready); err != nil || !ready.Ready {
		return errors.New("readiness failed")
	}
	id := fmt.Sprintf("e2e-%d", time.Now().UnixNano())
	query := url.Values{"user_id": {id}, "session_id": {id}}.Encode()
	defer api("DELETE", base+"/api/v1/chat/history?"+query, nil, nil)
	defer api("DELETE", base+"/api/v1/knowledge/documents/"+id, nil, nil)
	if _, err := api("POST", base+"/api/v1/knowledge/documents", map[string]string{"id": id, "title": id, "source": "e2echeck", "content": "When checking Pilot, inspect readiness, error rates and downstream latency. Reference " + id}, nil); err != nil {
		return errors.New("knowledge upload failed")
	}
	var hits []knowledge.SearchResult
	if _, err := api("GET", base+"/api/v1/knowledge/search?q="+url.QueryEscape(id)+"&limit=10", nil, &hits); err != nil {
		return errors.New("knowledge search failed")
	}
	found := false
	for _, h := range hits {
		if h.Document.ID == id {
			found = true
		}
	}
	if !found {
		return errors.New("search did not return the uploaded document identity")
	}
	var answer string
	traceID, err := api("POST", base+"/api/v1/chat", map[string]string{"user_id": id, "session_id": id, "query": "请查询知识库中 " + id + " 的检查建议并简短回答。"}, &answer)
	if err != nil || strings.TrimSpace(answer) == "" || len(traceID) != 32 {
		return errors.New("Chat answer or Trace ID missing")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	redis, err := redisclient.New(ctx, cfg.Redis)
	if err != nil {
		return errors.New("Redis unavailable")
	}
	defer redis.Close()
	messages, err := memory.NewShortTermMemory(redis, cfg.Redis.Memory).GetMessages(ctx, id, id)
	if err != nil || len(messages) != 2 || messages[0].Role != "user" || messages[1].Content != answer {
		return errors.New("Redis turn not persisted")
	}
	db, err := memory.OpenDB(ctx, cfg.Database)
	if err != nil {
		return errors.New("MySQL unavailable")
	}
	defer memory.CloseDB(db)
	history, err := memory.NewConversationHistoryManager(db).GetSessionHistory(ctx, id, id, 10)
	if err != nil || len(history) != 2 || history[0].Role != "user" || history[1].Content != answer {
		return errors.New("MySQL turn not persisted")
	}
	if !eventually(func() bool {
		var logs []observability.LogEntry
		_, err := api("GET", base+"/api/v1/observability/logs?limit=200", nil, &logs)
		if err != nil {
			return false
		}
		for _, l := range logs {
			if l.TraceID == traceID {
				return true
			}
		}
		return false
	}) {
		return errors.New("matching runtime log not exported")
	}
	if !eventually(func() bool {
		return rawContains(prom+"/api/v1/query?query="+url.QueryEscape(`pilot_http_requests_total{route="/api/v1/chat",status="200"}`), `"result":[{`)
	}) {
		return errors.New("Prometheus did not scrape successful Chat request")
	}
	if !eventually(func() bool { return rawContains(jaeger+"/api/traces/"+traceID, traceID) }) {
		return errors.New("matching Jaeger trace not exported")
	}
	return nil
}

func rawContains(endpoint, expected string) bool {
	resp, err := client.Get(endpoint)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	return err == nil && resp.StatusCode == 200 && strings.Contains(string(b), expected)
}
