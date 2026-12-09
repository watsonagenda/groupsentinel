package verify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/watsonagenda/groupsentinel/internal/llm"
)

// NewSearcher 按 provider 构造搜索适配器。三个 provider 都自带免费额度：
// 博查（国内，免费试用）、智谱（国内，按次很便宜）、Tavily（海外，免费 1000 次/月）。
func NewSearcher(provider, endpoint, apiKey string, timeout time.Duration) (Searcher, error) {
	p := strings.ToLower(strings.TrimSpace(provider))
	var def string
	switch p {
	case "bocha":
		def = "https://api.bocha.cn/v1/web-search"
	case "zhipu":
		def = "https://open.bigmodel.cn/api/paas/v4/web_search"
	case "tavily":
		def = "https://api.tavily.com/search"
	default:
		return nil, fmt.Errorf("verify.search.provider 无效：%q（可选 bocha / zhipu / tavily）", provider)
	}
	if strings.TrimSpace(apiKey) == "" {
		return nil, errors.New("verify.search.api_key 未配置（可用环境变量 QUNSHAO_VERIFY_SEARCH_KEY）")
	}
	if strings.TrimSpace(endpoint) == "" {
		endpoint = def
	}
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	return &httpSearcher{
		provider: p,
		endpoint: endpoint,
		apiKey:   apiKey,
		hc:       &http.Client{Timeout: timeout},
	}, nil
}

type httpSearcher struct {
	provider string
	endpoint string
	apiKey   string
	hc       *http.Client
}

func (s *httpSearcher) Search(ctx context.Context, query string, max int) ([]llm.Evidence, error) {
	if max <= 0 {
		max = 5
	}
	var body map[string]any
	switch s.provider {
	case "bocha":
		body = map[string]any{"query": query, "freshness": "oneWeek", "summary": true, "count": max}
	case "zhipu":
		body = map[string]any{"search_engine": "search_std", "search_query": query}
	case "tavily":
		body = map[string]any{"api_key": s.apiKey, "query": query, "max_results": max, "include_answer": false}
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.apiKey)
	resp, err := s.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("搜索请求失败: %w", err)
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("搜索返回 %d: %s", resp.StatusCode, truncateRunes(string(respBody), 160))
	}
	return extractEvidence(respBody, max), nil
}

// extractEvidence 用容错的方式从各家响应里收集搜索结果：
// 递归找到同时带 URL 与标题/摘要的对象。三家格式不同（bocha: data.webPages.value[]，
// zhipu: search_result[]，tavily: results[]），一套宽松提取覆盖全部。
func extractEvidence(raw []byte, max int) []llm.Evidence {
	var root any
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil
	}
	out := make([]llm.Evidence, 0, max)
	seen := make(map[string]bool)
	var walk func(v any)
	walk = func(v any) {
		if len(out) >= max {
			return
		}
		switch x := v.(type) {
		case []any:
			for _, it := range x {
				walk(it)
			}
		case map[string]any:
			title := firstStr(x, "title", "name")
			link := firstStr(x, "url", "link", "href")
			snippet := firstStr(x, "snippet", "content", "summary", "description", "text")
			if isHTTPURL(link) && (title != "" || snippet != "") && !seen[link] && len(out) < max {
				seen[link] = true
				out = append(out, llm.Evidence{
					Title:   truncateRunes(title, 100),
					Snippet: truncateRunes(snippet, 400),
					URL:     link,
				})
			}
			for _, vv := range x {
				walk(vv)
			}
		}
	}
	walk(root)
	return out
}

func firstStr(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func isHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
