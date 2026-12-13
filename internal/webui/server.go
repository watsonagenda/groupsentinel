// Package webui 是群哨的本地管理面板：配置、采样训练、卡片审阅、规则机制。
//
// 安全模型（红线的一部分）：
//   - 默认只监听 127.0.0.1，配合 Host 校验（防 DNS rebinding）；
//   - 登录令牌保存在数据目录（0600），会话是 HMAC 签名 Cookie（HttpOnly + SameSite=Strict）；
//   - 所有写操作要求自定义请求头 + Origin 校验 + JSON 体（防 CSRF），从不加 CORS 头；
//   - 面板没有任何发送消息的入口，只管理「筛选规则」与配置。
package webui

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/watsonagenda/groupsentinel/internal/analyze"
	"github.com/watsonagenda/groupsentinel/internal/config"
	"github.com/watsonagenda/groupsentinel/internal/llm"
	"github.com/watsonagenda/groupsentinel/internal/pipeline"
	"github.com/watsonagenda/groupsentinel/internal/store"
	"github.com/watsonagenda/groupsentinel/internal/train"
)

//go:embed static
var staticFS embed.FS

const (
	cookieName = "qunshao_session"
	csrfHeader = "X-Qunshao-WebUI"
)

// GroupRef 是群列表项。
type GroupRef struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// GroupSource 是 WebUI 需要的窄接口：只查群名/群列表，不暴露任何发送能力。
type GroupSource interface {
	GroupNames(ctx context.Context, ids []string) map[string]string
	GroupList(ctx context.Context) ([]GroupRef, error)
}

// Options 是 WebUI 的装配依赖。
type Options struct {
	CfgPath   string
	Cfg       *config.Config
	Store     *store.Store
	Pipeline  *pipeline.Pipeline
	Train     *train.Manager
	Analyze   *analyze.Service
	Analyzer  llm.Analyzer
	Groups    GroupSource
	Connected func() bool
	Dropped   func() int64
	Version   string
	StartedAt time.Time
	AppStatus func() any // 「一个软件」模式下伴随进程的即时状态（可空）
}

type Server struct {
	o      Options
	static fs.FS

	mu        sync.RWMutex
	tokenHash [32]byte
	secret    []byte

	limiter *loginLimiter
	srv     *http.Server
	ln      net.Listener
}

// New 初始化面板：准备登录令牌与会话密钥（首次运行时生成）。
func New(o Options) (*Server, error) {
	tok, err := LoadOrCreateToken(o.Store.Dir())
	if err != nil {
		return nil, fmt.Errorf("WebUI 登录令牌: %w", err)
	}
	secret, err := loadOrCreateSecret(o.Store.Dir())
	if err != nil {
		return nil, fmt.Errorf("WebUI 会话密钥: %w", err)
	}
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		return nil, err
	}
	if o.StartedAt.IsZero() {
		o.StartedAt = time.Now()
	}
	s := &Server{o: o, static: sub, limiter: newLoginLimiter()}
	s.setToken(tok)
	s.secret = secret
	mux := http.NewServeMux()
	s.routes(mux)
	s.srv = &http.Server{
		Handler:           s.securityHeaders(s.hostCheck(mux)),
		ReadHeaderTimeout: 5 * time.Second,
	}
	return s, nil
}

func (s *Server) routes(mux *http.ServeMux) {
	// 静态资源与 SPA 入口
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.FS(s.static))))
	mux.HandleFunc("GET /", s.handleIndex)

	// 认证
	mux.HandleFunc("POST /api/v1/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/v1/auth/logout", s.handleLogout)
	mux.HandleFunc("GET /api/v1/auth/session", s.api(s.handleSession))

	// 状态 / 配置 / 群 / 日报
	mux.HandleFunc("GET /api/v1/status", s.api(s.handleStatus))
	mux.HandleFunc("PUT /api/v1/profile", s.api(s.handleProfilePut))
	mux.HandleFunc("DELETE /api/v1/profile", s.api(s.handleProfileDelete))
	mux.HandleFunc("GET /api/v1/config", s.api(s.handleConfigGet))
	mux.HandleFunc("POST /api/v1/config", s.api(s.handleConfigPost))
	mux.HandleFunc("POST /api/v1/config/token-reset", s.api(s.handleTokenReset))
	mux.HandleFunc("GET /api/v1/groups", s.api(s.handleGroups))
	mux.HandleFunc("GET /api/v1/digest/preview", s.api(s.handleDigestPreview))

	// 采样训练
	mux.HandleFunc("GET /api/v1/train", s.api(s.handleTrainGet))
	mux.HandleFunc("POST /api/v1/train/start", s.api(s.handleTrainStart))
	mux.HandleFunc("POST /api/v1/train/stop", s.api(s.handleTrainStop))
	mux.HandleFunc("POST /api/v1/train/abandon", s.api(s.handleTrainAbandon))

	// 卡片 / 审阅 / 待定
	mux.HandleFunc("GET /api/v1/messages", s.api(s.handleMessages))
	mux.HandleFunc("GET /api/v1/pending", s.api(s.handlePending))
	mux.HandleFunc("POST /api/v1/reviews", s.api(s.handleReview))
	mux.HandleFunc("POST /api/v1/reviews/batch", s.api(s.handleReviewBatch))
	mux.HandleFunc("POST /api/v1/reviews/confirm-auto", s.api(s.handleConfirmAuto))
	mux.HandleFunc("GET /api/v1/reviews/stats", s.api(s.handleReviewStats))

	// 分析
	mux.HandleFunc("GET /api/v1/analysis", s.api(s.handleAnalysisStatus))
	mux.HandleFunc("POST /api/v1/analysis", s.api(s.handleAnalysisStart))
	mux.HandleFunc("GET /api/v1/analysis/latest", s.api(s.handleAnalysisLatest))
	mux.HandleFunc("GET /api/v1/analysis/{id}", s.api(s.handleAnalysisGet))
	mux.HandleFunc("POST /api/v1/analysis/{id}/accept", s.api(s.handleAnalysisAccept))

	// 规则
	mux.HandleFunc("GET /api/v1/rules", s.api(s.handleRulesList))
	mux.HandleFunc("POST /api/v1/rules", s.api(s.handleRuleCreate))
	mux.HandleFunc("PUT /api/v1/rules/{id}", s.api(s.handleRuleUpdate))
	mux.HandleFunc("DELETE /api/v1/rules/{id}", s.api(s.handleRuleDelete))
	mux.HandleFunc("POST /api/v1/rules/replay", s.api(s.handleRulesReplay))

	// 助理：把用户的解释整理成规则草稿（只落停用草稿，绝不自动生效）
	mux.HandleFunc("POST /api/v1/assistant/draft", s.api(s.handleAssistantDraft))
}

// ListenAndServe 绑定配置地址并阻塞服务。
func (s *Server) ListenAndServe() error {
	addr := net.JoinHostPort(s.o.Cfg.WebUI.Host, strconv.Itoa(s.o.Cfg.WebUI.Port))
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	s.ln = ln
	err = s.srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Shutdown 优雅关停。
func (s *Server) Shutdown(ctx context.Context) error {
	if s.srv == nil {
		return nil
	}
	return s.srv.Shutdown(ctx)
}

// URL 返回面板地址（不含令牌）。
func (s *Server) URL() string {
	return "http://" + net.JoinHostPort(s.o.Cfg.WebUI.Host, strconv.Itoa(s.o.Cfg.WebUI.Port)) + "/"
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	data, err := fs.ReadFile(s.static, "index.html")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "前端资源缺失")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(data)
}

// securityHeaders 统一加安全响应头（CSP 只允许同源资源）。
func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy",
			"default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

// hostCheck 防 DNS rebinding：非回环 Host 一律拒绝（除非显式 allow_remote）。
func (s *Server) hostCheck(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.hostAllowed(r.Host) {
			writeErr(w, http.StatusForbidden, "Host 不被允许（面板默认只服务本机）")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) hostAllowed(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.ToLower(strings.Trim(host, "[]"))
	switch host {
	case "127.0.0.1", "localhost", "::1":
		return true
	}
	if s.o.Cfg.WebUI.AllowRemote {
		return strings.EqualFold(host, s.o.Cfg.WebUI.Host)
	}
	return false
}

// api 包装需要登录的接口：会话校验 + 写操作 CSRF 三重校验。
func (s *Server) api(fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.authorized(r) {
			writeErr(w, http.StatusUnauthorized, "未登录或会话已过期")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if err := s.checkCSRF(r); err != nil {
				writeErr(w, http.StatusForbidden, err.Error())
				return
			}
		}
		fn(w, r)
	}
}

func (s *Server) checkCSRF(r *http.Request) error {
	if r.Header.Get(csrfHeader) != "1" {
		return errors.New("缺少 " + csrfHeader + " 请求头")
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		if !strings.HasSuffix(strings.ToLower(origin), strings.ToLower("//"+r.Host)) {
			return errors.New("Origin 与面板地址不匹配")
		}
	}
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		return errors.New("只接受 application/json 请求体")
	}
	return nil
}

// ---------- 令牌与会话密钥文件 ----------

// TokenPath 返回登录令牌文件路径。
func TokenPath(dir string) string { return filepath.Join(dir, "webui_token") }

func secretPath(dir string) string { return filepath.Join(dir, "webui_secret") }

// LoadOrCreateToken 读取登录令牌，不存在则生成并落盘（0600）。
func LoadOrCreateToken(dir string) (string, error) {
	data, err := os.ReadFile(TokenPath(dir))
	if err == nil {
		if tok := strings.TrimSpace(string(data)); tok != "" {
			return tok, nil
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	return ResetToken(dir)
}

// ResetToken 重新生成登录令牌（旧令牌立即失效）。
func ResetToken(dir string) (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	tok := hex.EncodeToString(buf)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(TokenPath(dir), []byte(tok+"\n"), 0o600); err != nil {
		return "", err
	}
	return tok, nil
}

func loadOrCreateSecret(dir string) ([]byte, error) {
	data, err := os.ReadFile(secretPath(dir))
	if err == nil && len(data) == 32 {
		return data, nil
	}
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	return resetSecret(dir)
}

func resetSecret(dir string) ([]byte, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(secretPath(dir), buf, 0o600); err != nil {
		return nil, err
	}
	return buf, nil
}

func (s *Server) setToken(tok string) {
	s.mu.Lock()
	s.tokenHash = sha256.Sum256([]byte(tok))
	s.mu.Unlock()
}
