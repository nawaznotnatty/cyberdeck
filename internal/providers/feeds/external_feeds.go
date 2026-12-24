package feeds

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

func (p *Provider) fetchJSON(ctx context.Context, url string) (map[string]any, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var out map[string]any
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256*1024)).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

func (p *Provider) fetchHN(ctx context.Context, baseURL string, max int) ([]providers.FeedItem, error) {
	base := strings.TrimRight(baseURL, "/")
	req, err := http.NewRequestWithContext(ctx, "GET", base+"/v0/topstories.json", nil)
	if err != nil {
		return nil, err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("hn status %d", resp.StatusCode)
	}
	var ids []int
	if err := json.NewDecoder(io.LimitReader(resp.Body, 128*1024)).Decode(&ids); err != nil {
		return nil, err
	}
	if len(ids) > max {
		ids = ids[:max]
	}
	out := make([]providers.FeedItem, 0, len(ids))
	for _, id := range ids {
		m, err := p.fetchJSON(ctx, fmt.Sprintf("%s/v0/item/%d.json", base, id))
		if err != nil {
			continue
		}
		title, _ := m["title"].(string)
		u, _ := m["url"].(string)
		score, _ := m["score"].(float64)
		if title != "" {
			out = append(out, providers.FeedItem{Title: title, URL: u, Score: int(score)})
		}
	}
	return out, nil
}
