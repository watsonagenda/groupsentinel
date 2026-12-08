package webui

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/watsonagenda/groupsentinel/internal/config"
)

// TestStaticReferencesResolve 保证 index.html 与 JS import 引用的文件都在 embed FS 里，
// 防止重构改名后前端 404（CI 里另有 node --check 语法门槛）。
func TestStaticReferencesResolve(t *testing.T) {
	idx, err := staticFS.ReadFile("static/index.html")
	if err != nil {
		t.Fatalf("读 index.html: %v", err)
	}
	refRe := regexp.MustCompile(`(?:src|href)="(/static/[^"]+)"`)
	for _, m := range refRe.FindAllStringSubmatch(string(idx), -1) {
		p := "static/" + strings.TrimPrefix(m[1], "/static/")
		if _, err := staticFS.ReadFile(p); err != nil {
			t.Fatalf("index.html 引用的 %s 不存在", m[1])
		}
	}

	files, err := fs.Glob(staticFS, "static/js/*.js")
	if err != nil || len(files) == 0 {
		t.Fatalf("没有找到前端 JS：%v", err)
	}
	importRe := regexp.MustCompile(`from\s+'(\./[^']+)'`)
	for _, file := range files {
		data, err := staticFS.ReadFile(file)
		if err != nil {
			t.Fatalf("读 %s: %v", file, err)
		}
		dir := file[:strings.LastIndex(file, "/")]
		for _, m := range importRe.FindAllStringSubmatch(string(data), -1) {
			target := dir + "/" + strings.TrimPrefix(m[1], "./")
			if _, err := staticFS.ReadFile(target); err != nil {
				t.Fatalf("%s 引用的 %s 不存在", file, m[1])
			}
		}
	}
}

func testServer(days int) *Server {
	return &Server{
		o:      Options{Cfg: &config.Config{WebUI: config.WebUI{SessionDays: days}}},
		secret: []byte("0123456789abcdef0123456789abcdef"),
	}
}

func TestSessionCookieRoundtrip(t *testing.T) {
	s := testServer(1)
	v := s.sessionValue()
	if !s.sessionValid(v) {
		t.Fatalf("合法会话校验失败")
	}
	if s.sessionValid(v + "0") {
		t.Fatalf("篡改签名不应通过")
	}
	// 过期会话（签名正确但 exp 已过）
	exp := strconv.FormatInt(time.Now().Add(-time.Hour).Unix(), 10)
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(exp))
	expired := exp + "." + hex.EncodeToString(mac.Sum(nil))
	if s.sessionValid(expired) {
		t.Fatalf("过期会话不应通过")
	}
	// 另一把密钥签的会话不应通过
	other := testServer(1)
	other.secret = []byte("ffffffffffffffffffffffffffffffff")
	if s.sessionValid(other.sessionValue()) {
		t.Fatalf("异密钥会话不应通过")
	}
}

func TestHostAllowed(t *testing.T) {
	cfg := &config.Config{WebUI: config.WebUI{Host: "127.0.0.1", Port: 8092}}
	s := &Server{o: Options{Cfg: cfg}}
	cases := map[string]bool{
		"127.0.0.1:8092":         true,
		"localhost:8092":         true,
		"[::1]:8092":             true,
		"evil.example:8092":      false,
		"192.168.1.5:8092":       false,
	}
	for host, want := range cases {
		if got := s.hostAllowed(host); got != want {
			t.Fatalf("hostAllowed(%q) = %v，想要 %v", host, got, want)
		}
	}

	cfg.WebUI.AllowRemote = true
	cfg.WebUI.Host = "192.168.1.5"
	if !s.hostAllowed("192.168.1.5:8092") {
		t.Fatalf("allow_remote 时配置的 Host 应放行")
	}
	if s.hostAllowed("192.168.1.6:8092") {
		t.Fatalf("allow_remote 时其它 Host 仍应拒绝")
	}
}

func TestTokenFileLifecycle(t *testing.T) {
	dir := t.TempDir()
	tok1, err := LoadOrCreateToken(dir)
	if err != nil || tok1 == "" {
		t.Fatalf("首次生成令牌失败：%v", err)
	}
	again, err := LoadOrCreateToken(dir)
	if err != nil || again != tok1 {
		t.Fatalf("再次读取应得到同一令牌：%q vs %q", again, tok1)
	}
	info, err := os.Stat(TokenPath(dir))
	if err != nil {
		t.Fatalf("令牌文件不存在：%v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("令牌文件权限 = %o，应为 600", perm)
	}
	tok2, err := ResetToken(dir)
	if err != nil || tok2 == tok1 {
		t.Fatalf("ResetToken 应生成不同令牌：%v", err)
	}
}

func TestSecretStableAcrossLoads(t *testing.T) {
	dir := t.TempDir()
	a, err := loadOrCreateSecret(dir)
	if err != nil || len(a) != 32 {
		t.Fatalf("生成会话密钥失败：%v", err)
	}
	b, err := loadOrCreateSecret(dir)
	if err != nil || string(a) != string(b) {
		t.Fatalf("会话密钥应持久化稳定")
	}
}
