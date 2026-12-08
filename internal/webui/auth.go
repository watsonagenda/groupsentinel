package webui

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------- 会话 Cookie ----------

func (s *Server) sessionValue() string {
	days := s.o.Cfg.WebUI.SessionDays
	if days <= 0 {
		days = 7
	}
	exp := time.Now().Add(time.Duration(days) * 24 * time.Hour).Unix()
	payload := strconv.FormatInt(exp, 10)
	s.mu.RLock()
	secret := s.secret
	s.mu.RUnlock()
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(payload))
	return payload + "." + hex.EncodeToString(mac.Sum(nil))
}

func (s *Server) sessionValid(v string) bool {
	payload, sigHex, ok := strings.Cut(v, ".")
	if !ok {
		return false
	}
	s.mu.RLock()
	secret := s.secret
	s.mu.RUnlock()
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(payload))
	got, err := hex.DecodeString(sigHex)
	if err != nil || subtle.ConstantTimeCompare(mac.Sum(nil), got) != 1 {
		return false
	}
	exp, err := strconv.ParseInt(payload, 10, 64)
	return err == nil && exp > time.Now().Unix()
}

// authorized 接受两种凭证：面板会话 Cookie，或 Bearer <登录令牌>（供脚本/curl 用）。
func (s *Server) authorized(r *http.Request) bool {
	if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
		tok := strings.TrimPrefix(auth, "Bearer ")
		sum := sha256.Sum256([]byte(tok))
		s.mu.RLock()
		ok := subtle.ConstantTimeCompare(sum[:], s.tokenHash[:]) == 1
		s.mu.RUnlock()
		if ok {
			return true
		}
	}
	c, err := r.Cookie(cookieName)
	if err != nil {
		return false
	}
	return s.sessionValid(c.Value)
}

func (s *Server) setSessionCookie(w http.ResponseWriter) {
	days := s.o.Cfg.WebUI.SessionDays
	if days <= 0 {
		days = 7
	}
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    s.sessionValue(),
		Path:     "/",
		MaxAge:   days * 86400,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     cookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
}

// ---------- 登录限流（按来源 IP，内存态即可） ----------

const (
	loginMaxFails  = 5
	loginFailWindow = 10 * time.Minute
	loginBlockFor  = 10 * time.Minute
)

type failState struct {
	count   int
	first   time.Time
	blocked time.Time // 封禁截止（零值=未封禁）
}

type loginLimiter struct {
	mu    sync.Mutex
	fails map[string]*failState
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{fails: make(map[string]*failState)}
}

func (l *loginLimiter) blocked(ip string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	st, ok := l.fails[ip]
	if !ok {
		return false
	}
	return now.Before(st.blocked)
}

func (l *loginLimiter) fail(ip string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	st, ok := l.fails[ip]
	if !ok || now.Sub(st.first) > loginFailWindow {
		l.fails[ip] = &failState{count: 1, first: now}
		return
	}
	st.count++
	if st.count >= loginMaxFails {
		st.blocked = now.Add(loginBlockFor)
		st.count = 0
		st.first = now
	}
}

func (l *loginLimiter) success(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.fails, ip)
}

func remoteIP(r *http.Request) string {
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// ---------- 认证接口 ----------

type loginReq struct {
	Token string `json:"token"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	// 登录也走同样的 CSRF 形状检查（前端统一带自定义头 + JSON 体）
	if err := s.checkCSRF(r); err != nil {
		writeErr(w, http.StatusForbidden, err.Error())
		return
	}
	ip := remoteIP(r)
	now := time.Now()
	if s.limiter.blocked(ip, now) {
		writeErr(w, http.StatusTooManyRequests, "尝试次数过多，请 10 分钟后再试")
		return
	}
	var req loginReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体需要是 JSON：{\"token\":\"…\"}")
		return
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(req.Token)))
	s.mu.RLock()
	ok := subtle.ConstantTimeCompare(sum[:], s.tokenHash[:]) == 1
	s.mu.RUnlock()
	if !ok {
		s.limiter.fail(ip, now)
		writeErr(w, http.StatusUnauthorized, "令牌不正确（见数据目录 webui_token 文件）")
		return
	}
	s.limiter.success(ip)
	s.setSessionCookie(w)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.clearSessionCookie(w)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"version":       s.o.Version,
	})
}
