package verify

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sync"
	"syscall"
	"time"
)

// LinkChecker 只做轻量可达性检查，不抓取或解析页面内容。
type LinkChecker interface {
	Check(ctx context.Context, rawURL string) LinkResult
}

// LinkResult 与 Result 的状态语义一致：ok / suspect / error。
type LinkResult struct {
	Status string
	Note   string
}

type linkCacheEntry struct {
	res LinkResult
	at  time.Time
}

type linkChecker struct {
	timeout      time.Duration
	maxPerHour   int
	dailyCap     int
	log          func(string, ...any)
	allowPrivate bool // 仅供同包测试的 httptest 回环服务使用

	hc *http.Client

	mu       sync.Mutex
	window   []time.Time
	dayStamp string
	dayCount int
	cache    map[string]linkCacheEntry
}

func NewLinkChecker(o Options) LinkChecker {
	return newLinkChecker(o, false)
}

func newLinkChecker(o Options, allowPrivate bool) *linkChecker {
	if o.Timeout <= 0 {
		o.Timeout = 5 * time.Second
	}
	if o.MaxPerHour <= 0 {
		o.MaxPerHour = 20
	}
	if o.DailyCap <= 0 {
		o.DailyCap = 100
	}
	if o.Log == nil {
		o.Log = func(string, ...any) {}
	}
	dialer := &net.Dialer{
		Timeout: o.Timeout,
		Control: func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil {
				return fmt.Errorf("链接检查地址无效: %w", err)
			}
			if !allowPrivate && isForbiddenIP(ap.Addr()) {
				return fmt.Errorf("链接检查禁止访问内网地址 %s", ap.Addr())
			}
			return nil
		},
	}
	lc := &linkChecker{
		timeout:    o.Timeout,
		maxPerHour: o.MaxPerHour,
		dailyCap:   o.DailyCap,
		log:        o.Log,
		allowPrivate: allowPrivate,
		cache:      make(map[string]linkCacheEntry),
		hc: &http.Client{
			Timeout: o.Timeout,
			Transport: &http.Transport{
				DialContext:           dialer.DialContext,
				Proxy:                 nil,
				TLSHandshakeTimeout:   o.Timeout,
				ResponseHeaderTimeout: o.Timeout,
				DisableKeepAlives:     true,
			},
		},
	}
	lc.hc.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			return errors.New("重定向次数过多")
		}
		// 初始 URL 可因测试模式放宽；重定向目标永远执行同一套安全校验。
		if safeLinkURL(req.URL.String(), false) == nil {
			return fmt.Errorf("重定向目标不安全：%s", req.URL)
		}
		return nil
	}
	return lc
}

// Check 只发 HEAD、只看状态码；网络错误和限流都 fail-open，不阻断原转发。
func (l *linkChecker) Check(ctx context.Context, rawURL string) LinkResult {
	u := safeLinkURL(rawURL, l.allowPrivate)
	if u == nil {
		return LinkResult{Status: "error", Note: "链接不安全，未检查"}
	}
	key := u.String()
	if res, ok := l.cached(key); ok {
		return res
	}
	if !l.reserve() {
		return LinkResult{Status: "error", Note: "链接检查额度已用完，本条未核实"}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodHead, key, nil)
	if err != nil {
		l.log("链接检查请求失败（不影响转发）：%v", err)
		return LinkResult{Status: "error", Note: "链接检查失败，本条未核实"}
	}
	req.Header.Set("User-Agent", "GroupSentinelLinkCheck/1.0")
	resp, err := l.hc.Do(req)
	if err != nil {
		l.log("链接检查失败（不影响转发）：%v", err)
		return LinkResult{Status: "error", Note: "链接检查失败，本条未核实"}
	}
	defer resp.Body.Close()

	res := classifyLinkStatus(resp.StatusCode)
	if res.Status != "error" {
		l.store(key, res)
	}
	return res
}

func classifyLinkStatus(code int) LinkResult {
	switch {
	case code >= 200 && code < 400:
		return LinkResult{Status: "ok", Note: "链接可达"}
	case code == http.StatusNotFound || code == http.StatusGone:
		return LinkResult{Status: "suspect", Note: fmt.Sprintf("链接返回 %d", code)}
	default:
		return LinkResult{Status: "error", Note: fmt.Sprintf("链接返回 %d，无法判断", code)}
	}
}

// safeLinkURL 限制为普通网页端口，避免链接检查被用来探测任意本机服务。
func safeLinkURL(raw string, allowPrivate bool) *url.URL {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil {
		return nil
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return nil
	}
	if !allowPrivate {
		switch u.Port() {
		case "":
		case "80", "443":
		default:
			return nil
		}
	}
	if !allowPrivate {
		if ip, err := netip.ParseAddr(u.Hostname()); err == nil && isForbiddenIP(ip) {
			return nil
		}
	}
	return u
}

func isForbiddenIP(ip netip.Addr) bool {
	return ip.IsUnspecified() || ip.IsLoopback() || ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast()
}

func (l *linkChecker) cached(key string) (LinkResult, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	c, ok := l.cache[key]
	if !ok || time.Since(c.at) >= 24*time.Hour {
		return LinkResult{}, false
	}
	return c.res, true
}

func (l *linkChecker) store(key string, res LinkResult) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cache[key] = linkCacheEntry{res: res, at: time.Now()}
	if len(l.cache) > 512 {
		cutoff := time.Now().Add(-24 * time.Hour)
		for k, c := range l.cache {
			if c.at.Before(cutoff) {
				delete(l.cache, k)
			}
		}
	}
}

func (l *linkChecker) reserve() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	day := now.Format("2006-01-02")
	if l.dayStamp != day {
		l.dayStamp, l.dayCount = day, 0
	}
	cutoff := now.Add(-time.Hour)
	kept := l.window[:0]
	for _, at := range l.window {
		if at.After(cutoff) {
			kept = append(kept, at)
		}
	}
	l.window = kept
	if len(l.window) >= l.maxPerHour || l.dayCount >= l.dailyCap {
		return false
	}
	l.window = append(l.window, now)
	l.dayCount++
	return true
}
