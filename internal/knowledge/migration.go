package knowledge

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
)

// MigrateWholeIndex reads an explicit legacy index without mutating it. Each target document
// uses the same staged-publication path as uploads; rerunning after a partial failure is safe.
func (s *Store) MigrateWholeIndex(ctx context.Context, source string) (int, error) {
	if source == s.index || !regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,200}$`).MatchString(source) {
		return 0, errors.New("invalid or identical migration source")
	}
	r, err := s.do(ctx, "GET", "/"+url.PathEscape(source)+"/_mapping", nil)
	if err != nil {
		return 0, err
	}
	var mapping map[string]struct {
		Mappings struct {
			Meta map[string]any `json:"_meta"`
		} `json:"mappings"`
	}
	if r.StatusCode != 200 {
		r.Body.Close()
		return 0, errors.New("migration source unavailable")
	}
	err = decodeResponse(r, &mapping)
	r.Body.Close()
	if err != nil {
		return 0, err
	}
	m, ok := mapping[source]
	if !ok || m.Mappings.Meta["pilot_schema"] == "chunks_v1" {
		return 0, errors.New("migration requires a legacy whole-document source")
	}
	body, _ := json.Marshal(map[string]any{"size": 100, "sort": []string{"_doc"}, "_source": []string{"id", "title", "content", "source", "metadata"}, "query": map[string]any{"match_all": map[string]any{}}})
	path := "/" + url.PathEscape(source) + "/_search?scroll=1m"
	scrollID := ""
	count := 0
	defer func() {
		if scrollID != "" {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.client.Timeout)
			defer cancel()
			payload, _ := json.Marshal(map[string]any{"scroll_id": []string{scrollID}})
			response, e := s.do(cleanup, "DELETE", "/_search/scroll", payload)
			if e == nil {
				response.Body.Close()
			}
		}
	}()
	for {
		r, err = s.do(ctx, "POST", path, body)
		if err != nil {
			return count, err
		}
		var page struct {
			ScrollID string `json:"_scroll_id"`
			Hits     struct {
				Hits []struct {
					ID     string   `json:"_id"`
					Source Document `json:"_source"`
				} `json:"hits"`
			} `json:"hits"`
		}
		if r.StatusCode != 200 {
			r.Body.Close()
			return count, errors.New("legacy index scan failed")
		}
		err = decodeResponse(r, &page)
		r.Body.Close()
		if err != nil {
			return count, err
		}
		scrollID = page.ScrollID
		if len(page.Hits.Hits) == 0 {
			return count, nil
		}
		for _, hit := range page.Hits.Hits {
			doc := hit.Source
			if doc.ID == "" {
				doc.ID = hit.ID
			}
			if _, err = s.Upsert(ctx, doc); err != nil {
				return count, err
			}
			count++
		}
		if scrollID == "" {
			return count, errors.New("legacy index scan missing continuation")
		}
		path = "/_search/scroll"
		body, _ = json.Marshal(map[string]any{"scroll": "1m", "scroll_id": scrollID})
	}
}
