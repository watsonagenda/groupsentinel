// Package verify 在重要消息转发前做可选的联网核实：
//
//	提取搜索词 → 搜索（博查 / 智谱 / Tavily）→ 第二个模型（或主模型）结合摘要判断真伪
//
// 设计约束：
//   - 默认关闭（verify.enabled 缺省 false）：开启后消息关键词会发送到搜索服务；
//   - fail-open：搜索/模型失败、额度用完都不阻断转发，只把结果标记为「未核实」；
//   - 只有判定为「存疑」时才降级（不转发、进日报/看板），其余情况照常转发；
//   - 配额 + 24 小时缓存，防止刷爆免费额度。
package verify

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/watsonagenda/groupsentinel/internal/llm"
	"github.com/watsonagenda/groupsentinel/internal/model"
)

// Searcher 是搜索适配器（博查 / 智谱 / Tavily 或测试桩）。
type Searcher interface {
	Search(ctx context.Context, query string, max int) ([]llm.Evidence, error)
}

// Judge 是核实判定器（由 llm.Client 实现）。
type Judge interface {
	VerifyActivity(ctx context.Context, text string, hits []llm.Evidence) (llm.Verification, error)
}

// Result 是一次核实的结果。
type Result struct {
	Status  string // ok（可信）/ suspect（存疑，应降级）/ error（失败，fail-open）/ quota（额度用完）
	Note    string
	Sources []string
}

// Options 是 New 的参数。
type Options struct {
	Searcher   Searcher
	Judge      Judge
	LinkChecker LinkChecker
	MaxPerHour int
	DailyCap   int
	Timeout    time.Duration
	MaxResults int
	Log        func(string, ...any)
}

const cacheTTL = 24 * time.Hour

type cacheEntry struct {
	res Result
	at  time.Time
}

type Service struct {
	searcher   Searcher
	judge      Judge
	linkChecker LinkChecker
	maxPerHour int
	dailyCap   int
	timeout    time.Duration
	maxResults int
	log        func(string, ...any)

	mu       sync.Mutex
	window   []time.Time
	dayStamp string
	dayCount int
	cache    map[string]cacheEntry
}

// New 构造核实服务。
func New(o Options) *Service {
	if o.MaxPerHour <= 0 {
		o.MaxPerHour = 10
	}
	if o.DailyCap <= 0 {
		o.DailyCap = 50
	}
	if o.Timeout <= 0 {
		o.Timeout = 12 * time.Second
	}
	if o.MaxResults <= 0 {
		o.MaxResults = 5
	}
	if o.Log == nil {
		o.Log = func(string, ...any) {}
	}
	return &Service{
		searcher:   o.Searcher,
		judge:      o.Judge,
		linkChecker: o.LinkChecker,
		maxPerHour: o.MaxPerHour,
		dailyCap:   o.DailyCap,
		timeout:    o.Timeout,
		maxResults: o.MaxResults,
		log:        o.Log,
		cache:      make(map[string]cacheEntry),
	}
}

var (
	urlRe    = regexp.MustCompile(`https?://\S+`)
	spaceRun = regexp.MustCompile(`\s+`)
)

// SearchQuery 从消息正文提炼搜索词：去掉链接、压平空白、截断。
func SearchQuery(text string) string {
	q := urlRe.ReplaceAllString(text, " ")
	q = strings.TrimSpace(spaceRun.ReplaceAllString(q, " "))
	r := []rune(q)
	if len(r) > 80 {
		q = string(r[:80])
	}
	return q
}

func firstURL(text string) string {
	return strings.TrimRight(urlRe.FindString(text), ".,;，。！？)】》\"'")
}

func cacheKey(query string) string {
	h := sha256.Sum256([]byte(query))
	return hex.EncodeToString(h[:])
}

// Verify 核实一条即将转发的消息。任何内部失败都返回 Status=error/quota，由调用方 fail-open。
func (s *Service) Verify(ctx context.Context, msg model.Message, _ llm.Verdict) Result {
	var linkNote string
	if s.linkChecker != nil {
		if raw := firstURL(msg.Text); raw != "" {
			vctx, cancel := context.WithTimeout(ctx, s.timeout)
			link := s.linkChecker.Check(vctx, raw)
			cancel()
			switch link.Status {
			case "suspect":
				res := Result{Status: "suspect", Note: link.Note, Sources: []string{raw}}
				return res
			case "ok":
				linkNote = link.Note
			}
		}
	}

	query := SearchQuery(msg.Text)
	if query == "" {
		return Result{Status: "error", Note: "消息为空，未能核实"}
	}
	key := cacheKey(query)

	s.mu.Lock()
	if c, ok := s.cache[key]; ok && time.Since(c.at) < cacheTTL {
		s.mu.Unlock()
		return c.res
	}
	if !s.reserveLocked() {
		s.mu.Unlock()
		return Result{Status: "quota", Note: "核实额度已用完，本条未核实"}
	}
	s.mu.Unlock()

	vctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()

	hits, err := s.searcher.Search(vctx, query, s.maxResults)
	if err != nil {
		s.log("核实搜索失败（不影响转发）：%v", err)
		return Result{Status: "error", Note: "搜索失败，本条未核实"}
	}

	verification, err := s.judge.VerifyActivity(vctx, msg.Text, hits)
	if err != nil {
		s.log("核实判定失败（不影响转发）：%v", err)
		return Result{Status: "error", Note: "核实模型失败，本条未核实"}
	}

	notes := make([]string, 0, 3)
	if linkNote != "" {
		notes = append(notes, linkNote)
	}
	if note := strings.TrimSpace(verification.Note); note != "" {
		notes = append(notes, note)
	}
	if p := strings.TrimSpace(verification.PriceNote); p != "" {
		notes = append(notes, p)
	}
	note := strings.Join(notes, "；")
	res := Result{Status: "ok", Note: note}
	if !verification.Genuine {
		res.Status = "suspect"
	}
	for _, h := range hits {
		if h.URL == "" {
			continue
		}
		res.Sources = append(res.Sources, h.URL)
		if len(res.Sources) >= 3 {
			break
		}
	}

	s.mu.Lock()
	s.cache[key] = cacheEntry{res: res, at: time.Now()}
	// 顺手清理过期缓存，避免常驻进程无限增长。
	if len(s.cache) > 512 {
		cutoff := time.Now().Add(-cacheTTL)
		for k, c := range s.cache {
			if c.at.Before(cutoff) {
				delete(s.cache, k)
			}
		}
	}
	s.mu.Unlock()
	return res
}

// reserveLocked 是滑动窗口小时配额 + 每日上限（与 sink 的限流同思路）。
func (s *Service) reserveLocked() bool {
	now := time.Now()
	day := now.Format("2006-01-02")
	if s.dayStamp != day {
		s.dayStamp, s.dayCount = day, 0
	}
	cutoff := now.Add(-time.Hour)
	kept := s.window[:0]
	for _, t := range s.window {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	s.window = kept
	if len(s.window) >= s.maxPerHour || s.dayCount >= s.dailyCap {
		return false
	}
	s.window = append(s.window, now)
	s.dayCount++
	return true
}
