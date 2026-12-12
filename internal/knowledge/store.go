package knowledge

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"pilot/internal/config"
)

const maxResponseBytes = 8 << 20

var ErrConflict = errors.New("knowledge document changed concurrently; retry upload")

type Document struct {
	ID         string            `json:"id"`
	Title      string            `json:"title"`
	Content    string            `json:"content"`
	Source     string            `json:"source,omitempty"`
	Metadata   map[string]string `json:"metadata,omitempty"`
	UpdatedAt  time.Time         `json:"updated_at"`
	DocID      string            `json:"doc_id,omitempty"`
	ChunkID    string            `json:"chunk_id,omitempty"`
	ChunkIndex int               `json:"chunk_index"`
	ChunkCount int               `json:"chunk_count"`
	StartRune  int               `json:"start_rune"`
	EndRune    int               `json:"end_rune"`
	Version    string            `json:"version,omitempty"`
}
type SearchResult struct {
	Document    Document `json:"document"`
	Score       float64  `json:"score"`
	BM25Score   float64  `json:"bm25_score"`
	VectorScore float64  `json:"vector_score"`
	RRFScore    float64  `json:"rrf_score"`
	RerankScore float64  `json:"rerank_score"`
	Method      string   `json:"method"`
	Degraded    bool     `json:"degraded"`
	Limitations []string `json:"limitations,omitempty"`
}
type SearchReport struct {
	Items       []SearchResult `json:"items"`
	Degraded    bool           `json:"degraded"`
	Limitations []string       `json:"limitations"`
	Method      string         `json:"method"`
}
type Embedder interface {
	EmbedDocuments(context.Context, []string) ([][]float64, error)
	EmbedQuery(context.Context, string) ([]float64, error)
}
type Reranker interface {
	Rerank(context.Context, string, []SearchResult) (map[string]float64, error)
}
type Observer interface {
	RecordRAG(string, time.Duration, int)
}
type Store struct {
	baseURL, username, password, index string
	client                             *http.Client
	embedder                           Embedder
	dims                               int
	rag                                config.RAGConfig
	reranker                           Reranker
	observer                           Observer
}

func (s *Store) SetReranker(r Reranker) { s.reranker = r }
func (s *Store) SetObserver(o Observer) { s.observer = o }

func NewStore(ctx context.Context, cfg config.ElasticsearchConfig, embedder Embedder, dimensions int, options ...config.RAGConfig) (*Store, error) {
	if embedder == nil || dimensions <= 0 || len(cfg.Addresses) == 0 || cfg.TimeoutSeconds <= 0 || cfg.KnowledgeIndex == "" {
		return nil, errors.New("invalid knowledge dependencies")
	}
	rag := config.DefaultRAG()
	if len(options) > 0 {
		rag = options[0]
	}
	if err := rag.Validate(); err != nil {
		return nil, err
	}
	endpoint := strings.TrimRight(cfg.Addresses[0], "/")
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, errors.New("invalid Elasticsearch address")
	}
	s := &Store{baseURL: endpoint, username: cfg.Username, password: cfg.Password, index: cfg.KnowledgeIndex, client: &http.Client{Timeout: time.Duration(cfg.TimeoutSeconds) * time.Second}, embedder: embedder, dims: dimensions, rag: rag}
	if err = s.Ping(ctx); err != nil {
		return nil, err
	}
	if err = s.ensureIndex(ctx); err != nil {
		return nil, err
	}
	return s, nil
}
func (s *Store) Ping(ctx context.Context) error {
	r, e := s.do(ctx, "GET", "/", nil)
	if e != nil {
		return e
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return statusError("ping Elasticsearch", r)
	}
	return nil
}

type manifest struct {
	DocID       string `json:"doc_id"`
	Version     string `json:"version"`
	ContentHash string `json:"content_hash"`
	ChunkCount  int    `json:"chunk_count"`
}
type manifestRecord struct {
	Error  json.RawMessage `json:"error,omitempty"`
	Source manifest        `json:"_source"`
	Found  bool            `json:"found"`
	Seq    int64           `json:"_seq_no"`
	Term   int64           `json:"_primary_term"`
}

func (s *Store) manifestIndex() string { return s.index + "_manifests" }
func (s *Store) getManifest(ctx context.Context, id string) (manifestRecord, error) {
	r, err := s.do(ctx, "GET", "/"+url.PathEscape(s.manifestIndex())+"/_doc/"+url.PathEscape(id), nil)
	if err != nil {
		return manifestRecord{}, err
	}
	defer r.Body.Close()
	if r.StatusCode == 404 {
		return manifestRecord{}, nil
	}
	if r.StatusCode != 200 {
		return manifestRecord{}, statusError("read knowledge manifest", r)
	}
	var record manifestRecord
	if err = decodeResponse(r, &record); err != nil {
		return record, err
	}
	if !record.Found || record.Source.Version == "" {
		return record, errors.New("invalid manifest response")
	}
	return record, nil
}

func (s *Store) Upsert(ctx context.Context, doc Document) (Document, error) {
	doc.Title = strings.TrimSpace(doc.Title)
	doc.Content = strings.TrimSpace(doc.Content)
	doc.Source = strings.TrimSpace(doc.Source)
	if doc.Title == "" || doc.Content == "" {
		return Document{}, errors.New("empty knowledge document")
	}
	if doc.ID == "" {
		doc.ID = hashText(doc.Source + "\x00" + doc.Title)[:32]
	}
	doc.DocID = doc.ID
	old, err := s.getManifest(ctx, doc.ID)
	if err != nil {
		return Document{}, err
	}
	canonical, _ := json.Marshal(struct {
		Title, Content, Source string
		Metadata               map[string]string
	}{doc.Title, doc.Content, doc.Source, doc.Metadata})
	contentHash := hashText(string(canonical) + fmt.Sprintf("/%d/%d", s.rag.ChunkSize, s.rag.ChunkOverlap))
	if old.Found && old.Source.ContentHash == contentHash {
		doc.Version = old.Source.Version
		doc.ChunkCount = old.Source.ChunkCount
		return doc, nil
	}
	chunks, err := ChunkText(doc.Content, s.rag.ChunkSize, s.rag.ChunkOverlap)
	if err != nil {
		return Document{}, err
	}
	token := make([]byte, 16)
	if _, err = rand.Read(token); err != nil {
		return Document{}, err
	}
	doc.Version = hex.EncodeToString(token)
	doc.UpdatedAt = time.Now().UTC()
	doc.ChunkCount = len(chunks)
	vectors := make([][]float64, 0, len(chunks))
	for start := 0; start < len(chunks); start += 10 {
		end := min(start+10, len(chunks))
		texts := make([]string, 0, end-start)
		for _, chunk := range chunks[start:end] {
			texts = append(texts, doc.Title+"\n\n"+chunk.Content)
		}
		batch, e := s.embedder.EmbedDocuments(ctx, texts)
		if e != nil {
			return Document{}, fmt.Errorf("embed knowledge chunks: %w", e)
		}
		if len(batch) != len(texts) {
			return Document{}, errors.New("invalid embedding count")
		}
		for _, v := range batch {
			if !validVector(v, s.dims) {
				return Document{}, errors.New("invalid chunk vector")
			}
		}
		vectors = append(vectors, batch...)
	}
	var bulk bytes.Buffer
	for i, chunk := range chunks {
		item := doc
		item.Content = chunk.Content
		item.StartRune = chunk.StartRune
		item.EndRune = chunk.EndRune
		item.ChunkIndex = i
		item.ChunkID = hashText(doc.ID + "/" + contentHash + fmt.Sprintf("/%d", i))
		metadata, _ := json.Marshal(map[string]any{"index": map[string]any{"_index": s.index, "_id": doc.Version + "-" + item.ChunkID}})
		payload, _ := json.Marshal(struct {
			Document
			Embedding []float64 `json:"embedding"`
		}{item, vectors[i]})
		bulk.Write(metadata)
		bulk.WriteByte('\n')
		bulk.Write(payload)
		bulk.WriteByte('\n')
	}
	rollback := func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if e := s.deleteVersion(cleanup, doc.ID, doc.Version); e != nil {
			slog.WarnContext(ctx, "knowledge staging cleanup failed", "doc_id", doc.ID, "version", doc.Version)
		}
	}
	r, err := s.do(ctx, "POST", "/_bulk?refresh=wait_for", bulk.Bytes())
	if err != nil {
		rollback()
		return Document{}, err
	}
	var response struct {
		Errors bool `json:"errors"`
		Items  []map[string]struct {
			Status int `json:"status"`
		} `json:"items"`
	}
	if r.StatusCode != 200 {
		err = statusError("bulk index knowledge", r)
	} else {
		err = decodeResponse(r, &response)
	}
	r.Body.Close()
	if err == nil && (response.Errors || len(response.Items) != len(chunks)) {
		err = errors.New("partial knowledge bulk write")
	}
	if err == nil {
		for _, item := range response.Items {
			if item["index"].Status < 200 || item["index"].Status >= 300 {
				err = errors.New("knowledge chunk write failed")
				break
			}
		}
	}
	if err != nil {
		rollback()
		return Document{}, err
	}
	next := manifest{DocID: doc.ID, Version: doc.Version, ContentHash: contentHash, ChunkCount: len(chunks)}
	body, _ := json.Marshal(next)
	params := "?refresh=wait_for&op_type=create"
	if old.Found {
		params = fmt.Sprintf("?refresh=wait_for&if_seq_no=%d&if_primary_term=%d", old.Seq, old.Term)
	}
	r, err = s.do(ctx, "PUT", "/"+url.PathEscape(s.manifestIndex())+"/_doc/"+url.PathEscape(doc.ID)+params, body)
	if err != nil {
		// A lost response can follow a successful CAS. Read back before deciding whether rollback is safe.
		checkCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		current, readErr := s.getManifest(checkCtx, doc.ID)
		if readErr == nil && current.Found && current.Source.Version == doc.Version {
			return doc, nil
		}
		return Document{}, errors.New("knowledge publication outcome uncertain; retry identical upload")
	}
	if r.StatusCode == 409 {
		r.Body.Close()
		rollback()
		return Document{}, ErrConflict
	}
	if r.StatusCode != 200 && r.StatusCode != 201 {
		err = statusError("publish knowledge version", r)
		r.Body.Close()
		rollback()
		return Document{}, err
	}
	r.Body.Close()
	if old.Found {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if err = s.deleteVersion(cleanup, doc.ID, old.Source.Version); err != nil {
			slog.WarnContext(ctx, "old knowledge generation cleanup failed", "doc_id", doc.ID)
		}
	}
	return doc, nil
}

func (s *Store) Delete(ctx context.Context, id string) (bool, error) {
	old, err := s.getManifest(ctx, id)
	if err != nil {
		return false, err
	}
	if !old.Found {
		return false, nil
	}
	path := fmt.Sprintf("/%s/_doc/%s?refresh=wait_for&if_seq_no=%d&if_primary_term=%d", url.PathEscape(s.manifestIndex()), url.PathEscape(id), old.Seq, old.Term)
	r, err := s.do(ctx, "DELETE", path, nil)
	if err != nil {
		return false, err
	}
	defer r.Body.Close()
	if r.StatusCode == 409 {
		return false, ErrConflict
	}
	if r.StatusCode != 200 {
		return false, statusError("delete manifest", r)
	}
	// Once unpublished, remaining physical chunks are invisible to all readers. Cleanup failure is observable.
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err = s.deleteVersion(cleanup, id, old.Source.Version); err != nil {
		slog.WarnContext(ctx, "deleted knowledge generation cleanup failed", "doc_id", id)
	}
	return true, nil
}
func (s *Store) deleteVersion(ctx context.Context, id, version string) error {
	body, _ := json.Marshal(map[string]any{"query": map[string]any{"bool": map[string]any{"filter": []any{map[string]any{"term": map[string]any{"doc_id": id}}, map[string]any{"term": map[string]any{"version": version}}}}}})
	r, err := s.do(ctx, "POST", "/"+url.PathEscape(s.index)+"/_delete_by_query?refresh=true", body)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return statusError("delete chunk version", r)
	}
	var result struct {
		Failures []json.RawMessage `json:"failures"`
		TimedOut bool              `json:"timed_out"`
	}
	if err = decodeResponse(r, &result); err != nil {
		return err
	}
	if len(result.Failures) > 0 || result.TimedOut {
		return errors.New("chunk cleanup incomplete")
	}
	return nil
}

func (s *Store) Search(ctx context.Context, query string, limit int) ([]SearchResult, error) {
	report, err := s.SearchDetailed(ctx, query, limit)
	return report.Items, err
}
func (s *Store) SearchDetailed(ctx context.Context, query string, limit int) (report SearchReport, err error) {
	started := time.Now()
	ctx, span := otel.Tracer("pilot/rag").Start(ctx, "rag.search")
	defer span.End()
	defer func() {
		outcome := "success"
		if err != nil {
			outcome = "error"
		} else if report.Degraded {
			outcome = "degraded"
		}
		span.SetAttributes(attribute.String("pilot.rag.outcome", outcome), attribute.Int("pilot.rag.results", len(report.Items)))
		if s.observer != nil {
			s.observer.RecordRAG(outcome, time.Since(started), len(report.Items))
		}
	}()
	query = strings.TrimSpace(query)
	if query == "" || len([]rune(query)) > 1000 || limit < 1 || limit > 50 {
		return report, errors.New("invalid search query/limit")
	}
	candidateLimit := min(500, max(10, limit*s.rag.CandidateMultiplier))
	type recall struct {
		name  string
		items []SearchResult
		err   error
	}
	out := make(chan recall, 2)
	go func() {
		payload := map[string]any{"size": candidateLimit, "_source": map[string]any{"excludes": []string{"embedding"}}, "query": map[string]any{"bool": map[string]any{"should": []any{map[string]any{"multi_match": map[string]any{"query": query, "fields": []string{"title^3", "content", "source^2"}}}, map[string]any{"match_phrase": map[string]any{"content": map[string]any{"query": query, "boost": 4}}}, map[string]any{"term": map[string]any{"doc_id": map[string]any{"value": query, "boost": 20}}}}, "minimum_should_match": 1}}}
		items, e := s.search(ctx, payload)
		out <- recall{"bm25", items, e}
	}()
	go func() {
		vector, e := s.embedder.EmbedQuery(ctx, query)
		if e == nil && !validVector(vector, s.dims) {
			e = errors.New("invalid query vector")
		}
		var items []SearchResult
		if e == nil {
			items, e = s.search(ctx, map[string]any{"size": candidateLimit, "_source": map[string]any{"excludes": []string{"embedding"}}, "knn": map[string]any{"field": "embedding", "query_vector": vector, "k": candidateLimit, "num_candidates": max(100, candidateLimit*2)}})
		}
		out <- recall{"vector", items, e}
	}()
	channels := map[string]recall{}
	report = SearchReport{Items: make([]SearchResult, 0), Limitations: make([]string, 0), Method: "hybrid_rrf"}
	for range 2 {
		r := <-out
		channels[r.name] = r
		if r.err != nil {
			report.Degraded = true
			report.Limitations = append(report.Limitations, r.name+" unavailable")
		}
	}
	sort.Strings(report.Limitations)
	if ctx.Err() != nil {
		return report, ctx.Err()
	}
	if channels["bm25"].err != nil && channels["vector"].err != nil {
		return report, errors.New("both knowledge recall channels failed")
	}
	if channels["bm25"].err != nil {
		report.Method = "vector"
	} else if channels["vector"].err != nil {
		report.Method = "bm25"
	}
	// Check the active manifest snapshot before fusion. Staged/retired versions never become evidence.
	active, e := s.activeVersions(ctx, append(append([]SearchResult{}, channels["bm25"].items...), channels["vector"].items...))
	if e != nil {
		return report, e
	}
	filter := func(items []SearchResult) []SearchResult {
		result := make([]SearchResult, 0, len(items))
		for _, item := range items {
			if item.Document.Version != "" && active[item.Document.DocID] == item.Document.Version {
				result = append(result, item)
			}
		}
		return result
	}
	report.Items = reciprocalRankFusion(filter(channels["bm25"].items), filter(channels["vector"].items), candidateLimit*2)
	for i := range report.Items {
		item := &report.Items[i]
		item.RerankScore = lexicalScore(query, item.Document)
		item.Score = item.RRFScore + 0.01*item.RerankScore
	}
	if s.rag.RerankerMode == "model" && len(report.Items) > 0 {
		if len(report.Items) > 50 {
			report.Items = report.Items[:50]
		}
		var scores map[string]float64
		var rerankErr error
		if s.reranker == nil {
			rerankErr = errors.New("reranker unavailable")
		} else {
			scores, rerankErr = s.reranker.Rerank(ctx, query, report.Items)
		}
		if rerankErr == nil {
			for _, item := range report.Items {
				score, ok := scores[item.Document.ChunkID]
				if !ok || math.IsNaN(score) || math.IsInf(score, 0) || score < 0 || score > 1 {
					rerankErr = errors.New("incomplete rerank scores")
					break
				}
			}
		}
		if rerankErr != nil {
			reason := "invalid_output"
			if errors.Is(rerankErr, context.DeadlineExceeded) || errors.Is(rerankErr, context.Canceled) {
				reason = "timeout"
			} else if rerankErr.Error() == "reranker_upstream_error" {
				reason = "upstream_error"
			} else if s.reranker == nil {
				reason = "not_configured"
			}
			slog.WarnContext(ctx, "model reranker failed; lexical fallback", "reason", reason)
			report.Degraded = true
			report.Limitations = append(report.Limitations, "model reranker unavailable ("+reason+"); lexical fallback")
		} else {
			for i := range report.Items {
				report.Items[i].RerankScore = scores[report.Items[i].Document.ChunkID]
				report.Items[i].Score = report.Items[i].RerankScore + report.Items[i].RRFScore*0.01
			}
		}
	}
	if ctx.Err() != nil {
		return report, ctx.Err()
	}
	sort.SliceStable(report.Items, func(i, j int) bool {
		if report.Items[i].Score == report.Items[j].Score {
			return report.Items[i].Document.ChunkID < report.Items[j].Document.ChunkID
		}
		return report.Items[i].Score > report.Items[j].Score
	})
	selected := make([]SearchResult, 0, limit)
	counts := map[string]int{}
	for _, item := range report.Items {
		if counts[item.Document.DocID] >= s.rag.MaxChunksPerDoc {
			continue
		}
		counts[item.Document.DocID]++
		item.Method = report.Method
		item.Degraded = report.Degraded
		item.Limitations = report.Limitations
		selected = append(selected, item)
		if len(selected) == limit {
			break
		}
	}
	report.Items = selected
	return report, nil
}

func (s *Store) activeVersions(ctx context.Context, items []SearchResult) (map[string]string, error) {
	ids := make([]string, 0)
	seen := map[string]bool{}
	for _, item := range items {
		if id := item.Document.DocID; id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	versions := map[string]string{}
	if len(ids) == 0 {
		return versions, nil
	}
	sort.Strings(ids)
	body, _ := json.Marshal(map[string]any{"ids": ids})
	r, err := s.do(ctx, "POST", "/"+url.PathEscape(s.manifestIndex())+"/_mget", body)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return nil, statusError("read active versions", r)
	}
	var result struct {
		Docs []manifestRecord `json:"docs"`
	}
	if err = decodeResponse(r, &result); err != nil {
		return nil, err
	}
	if len(result.Docs) != len(ids) {
		return nil, errors.New("incomplete active manifest response")
	}
	for _, doc := range result.Docs {
		if len(doc.Error) > 0 {
			return nil, errors.New("active manifest query failed")
		}
		if doc.Found {
			if !seen[doc.Source.DocID] || doc.Source.Version == "" {
				return nil, errors.New("invalid active manifest")
			}
			versions[doc.Source.DocID] = doc.Source.Version
		}
	}
	return versions, nil
}
func (s *Store) search(ctx context.Context, payload any) ([]SearchResult, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	r, err := s.do(ctx, "POST", "/"+url.PathEscape(s.index)+"/_search", body)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return nil, statusError("search chunks", r)
	}
	var result struct {
		TimedOut bool `json:"timed_out"`
		Shards   struct {
			Failed int `json:"failed"`
		} `json:"_shards"`
		Hits struct {
			Hits []struct {
				Score  float64  `json:"_score"`
				Source Document `json:"_source"`
			} `json:"hits"`
		} `json:"hits"`
	}
	if err = decodeResponse(r, &result); err != nil {
		return nil, err
	}
	if result.TimedOut || result.Shards.Failed > 0 {
		return nil, errors.New("knowledge recall returned partial shard results")
	}
	items := make([]SearchResult, 0, len(result.Hits.Hits))
	for _, hit := range result.Hits.Hits {
		items = append(items, SearchResult{Document: hit.Source, Score: hit.Score})
	}
	return items, nil
}
func reciprocalRankFusion(a, b []SearchResult, limit int) []SearchResult {
	items := map[string]SearchResult{}
	for channel, ranking := range [][]SearchResult{a, b} {
		seen := map[string]bool{}
		for rank, item := range ranking {
			key := item.Document.ChunkID
			if key == "" {
				key = item.Document.ID
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			fused, ok := items[key]
			if !ok {
				fused = item
				fused.Score = 0
			}
			if channel == 0 {
				fused.BM25Score = item.Score
			} else {
				fused.VectorScore = item.Score
			}
			fused.RRFScore += 1 / (60 + float64(rank+1))
			fused.Score = fused.RRFScore
			items[key] = fused
		}
	}
	result := make([]SearchResult, 0, len(items))
	for _, item := range items {
		result = append(result, item)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Score == result[j].Score {
			return result[i].Document.ChunkID+result[i].Document.ID < result[j].Document.ChunkID+result[j].Document.ID
		}
		return result[i].Score > result[j].Score
	})
	if len(result) > limit {
		result = result[:limit]
	}
	return result
}
func lexicalScore(query string, doc Document) float64 {
	q := strings.ToLower(query)
	text := strings.ToLower(doc.Title + "\n" + doc.Content)
	score := 0.0
	if strings.Contains(text, q) {
		score += 0.5
	}
	if strings.EqualFold(doc.DocID, query) {
		score += 0.4
	}
	terms := strings.Fields(q)
	for _, term := range terms {
		if strings.Contains(text, term) {
			score += 0.1 / float64(len(terms))
		}
	}
	return min(1, score)
}
func validVector(v []float64, dims int) bool {
	if len(v) != dims {
		return false
	}
	nonzero := false
	for _, x := range v {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return false
		}
		nonzero = nonzero || x != 0
	}
	return nonzero
}
func hashText(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}
func (s *Store) do(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, s.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
		if strings.HasPrefix(path, "/_bulk") {
			req.Header.Set("Content-Type", "application/x-ndjson")
		}
	}
	if s.username != "" {
		req.SetBasicAuth(s.username, s.password)
	}
	return s.client.Do(req)
}
func decodeResponse(r *http.Response, dst any) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxResponseBytes+1))
	if err != nil {
		return err
	}
	if len(body) > maxResponseBytes {
		return errors.New("Elasticsearch response exceeds budget")
	}
	return json.Unmarshal(body, dst)
}
func statusError(action string, r *http.Response) error {
	return fmt.Errorf("%s: status %d", action, r.StatusCode)
}

func (s *Store) ensureIndex(ctx context.Context) error {
	properties := map[string]any{}
	for _, key := range []string{"id", "doc_id", "chunk_id", "version", "source"} {
		properties[key] = map[string]any{"type": "keyword"}
	}
	for _, key := range []string{"title", "content"} {
		properties[key] = map[string]any{"type": "text"}
	}
	for _, key := range []string{"chunk_index", "chunk_count", "start_rune", "end_rune"} {
		properties[key] = map[string]any{"type": "integer"}
	}
	properties["metadata"] = map[string]any{"type": "object", "enabled": false}
	properties["updated_at"] = map[string]any{"type": "date"}
	properties["embedding"] = map[string]any{"type": "dense_vector", "dims": s.dims, "index": true, "similarity": "cosine"}
	for _, index := range []string{s.index, s.manifestIndex()} {
		path := "/" + url.PathEscape(index)
		r, err := s.do(ctx, "HEAD", path, nil)
		if err != nil {
			return err
		}
		status := r.StatusCode
		r.Body.Close()
		mapping := map[string]any{"mappings": map[string]any{"dynamic": "strict", "_meta": map[string]any{"pilot_schema": "chunks_v1"}, "properties": properties}}
		if index == s.manifestIndex() {
			mapping = map[string]any{"mappings": map[string]any{"dynamic": "strict", "properties": map[string]any{"doc_id": map[string]any{"type": "keyword"}, "version": map[string]any{"type": "keyword"}, "content_hash": map[string]any{"type": "keyword"}, "chunk_count": map[string]any{"type": "integer"}}}}
		}
		if status == 404 {
			body, _ := json.Marshal(mapping)
			r, err = s.do(ctx, "PUT", path, body)
			if err != nil {
				return err
			}
			if r.StatusCode != 200 {
				err = statusError("create knowledge index", r)
			}
			r.Body.Close()
			if err != nil {
				return err
			}
		} else if status != 200 {
			return fmt.Errorf("inspect index: status %d", status)
		}
		if index == s.index {
			r, err = s.do(ctx, "GET", path+"/_mapping", nil)
			if err != nil {
				return err
			}
			if r.StatusCode != 200 {
				r.Body.Close()
				return errors.New("cannot inspect knowledge mapping")
			}
			var mappings map[string]struct {
				Mappings struct {
					Meta       map[string]any `json:"_meta"`
					Properties map[string]struct {
						Type string `json:"type"`
						Dims int    `json:"dims"`
					} `json:"properties"`
				} `json:"mappings"`
			}
			err = decodeResponse(r, &mappings)
			r.Body.Close()
			if err != nil {
				return err
			}
			m, ok := mappings[s.index]
			if !ok || m.Mappings.Meta["pilot_schema"] != "chunks_v1" || m.Mappings.Properties["embedding"].Dims != s.dims || m.Mappings.Properties["doc_id"].Type != "keyword" || m.Mappings.Properties["chunk_id"].Type != "keyword" || m.Mappings.Properties["version"].Type != "keyword" {
				return errors.New("knowledge index schema/vector dimension incompatible; migrate to a new index following docs/RAG_MIGRATION.md")
			}
		}
	}
	return nil
}
