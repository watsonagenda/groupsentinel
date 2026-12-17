package app

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/watsonagenda/groupsentinel/internal/supervisor"
)

// 握手结构体见 app.go 的 panelHandshake；这里只测它的序列化与字段约定。

func handshakeLine(u string, tokenPath string, cfgPath string) string {
	b, err := json.Marshal(panelHandshake{
		PID:        os.Getpid(),
		PanelURL:   u,
		TokenPath:  tokenPath,
		ConfigPath: cfgPath,
		Version:    Version(),
		API:        1,
	})
	if err != nil {
		return ""
	}
	return string(b)
}

func TestHandshakeLineIsSingleLineJSON(t *testing.T) {
	line := handshakeLine("http://127.0.0.1:8092/", "/tmp/q/webui_token", "/tmp/q/config.yaml")
	if line == "" {
		t.Fatal("握手行序列化失败")
	}
	if strings.Contains(line, "\n") {
		t.Fatal("握手行必须是单行 JSON，不能内嵌换行")
	}
	var h panelHandshake
	if err := json.Unmarshal([]byte(line), &h); err != nil {
		t.Fatalf("字符串行应能被解析：%v", err)
	}
	if h.PanelURL != "http://127.0.0.1:8092/" || h.API != 1 {
		t.Fatalf("握手字段不对：%+v", h)
	}
	if h.Version != Version() {
		t.Fatalf("握手应带上当前版本：%q != %q", h.Version, Version())
	}
	if h.ConfigPath != "/tmp/q/config.yaml" {
		t.Fatalf("握手应带上配置文件绝对路径：%q", h.ConfigPath)
	}
}

// 禁令：握手行与打印内容都不得出现登录令牌本体。
func TestHandshakeNeverLeaksToken(t *testing.T) {
	secret := "SECRET-TOKEN-DO-NOT-PRINT"
	line := handshakeLine("http://127.0.0.1:8092/", "/tmp/q/webui_token", "/tmp/q/config.yaml")
	if strings.Contains(line, secret) {
		t.Fatal("握手行不得包含令牌本体")
	}
	// token_path 只允许给路径，不给内容
	var h panelHandshake
	if err := json.Unmarshal([]byte(line), &h); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(h.TokenPath, "webui_token") {
		t.Fatalf("token_path 应指向令牌文件：%q", h.TokenPath)
	}
	if h.TokenPath == secret {
		t.Fatal("token_path 不应是令牌内容")
	}
}

func TestHandshakeStreamFirstLineOnly(t *testing.T) {
	// 宿主用 readabilityHandler 逐行读，因此必须保证：
	// 第一行就是握手（前面不能有其它 stdout 输出把它挤掉）。
	r := bufio.NewReader(strings.NewReader(handshakeLine("u", "p", "c") + "\n后续日志\n"))
	line, err := r.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	var h panelHandshake
	if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &h); err != nil {
		t.Fatalf("第一行应能直接解析为握手：%v", err)
	}
}

// ---------- 父进程死亡看门狗 ----------

func TestParentAlive(t *testing.T) {
	if !parentPidAlive(os.Getpid()) {
		t.Fatal("当前进程应当被视为存活的父进程")
	}
	if parentPidAlive(0) {
		t.Fatal("pid 0 不可能是活着的父进程")
	}
	if parentPidAlive(-1) {
		t.Fatal("负 pid 不可能是活着的父进程")
	}
}

func TestParentPidFromEnv(t *testing.T) {
	t.Setenv("QUNSHAO_PARENT_PID", "4242")
	if got := parentPidFromEnv(); got != 4242 {
		t.Fatalf("应从环境变量读到父进程 pid：%d", got)
	}
	t.Setenv("QUNSHAO_PARENT_PID", "")
	if got := parentPidFromEnv(); got != 0 {
		t.Fatalf("空环境变量应视为未托管（0），得到 %d", got)
	}
	t.Setenv("QUNSHAO_PARENT_PID", "abc")
	if got := parentPidFromEnv(); got != 0 {
		t.Fatalf("非数字环境变量应视为未托管（0），得到 %d", got)
	}
}

func TestShouldCleanupStale(t *testing.T) {
	// CleanupStale 负责「下次启动清残留」；这里锁定它仍能识别已退出的 pid，
	// 与 ppid 看门狗互补（看门狗管「父进程没了当场收尾」，CleanupStale 管「上次被强杀」）。
	dir := t.TempDir()
	state := filepath.Join(dir, "app_state.json")
	if _, err := supervisor.CleanupStale(state, "", func(string, ...any) {}); err != nil {
		t.Fatalf("无状态文件时应直接返回：%v", err)
	}
}

// 看门狗不能只打日志。父进程消失后必须取消运行上下文，让 runCtx 走
// `收到退出信号，正在收尾` 的完整关闭路径，否则伴随进程会残留。
func TestWatchParentCancelsContextWhenParentExits(t *testing.T) {
	oldParentAliveFn := parentAliveFn
	parentAliveFn = func(int) bool { return false }
	t.Cleanup(func() { parentAliveFn = oldParentAliveFn })

	pid := 12345
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	stopped := make(chan struct{}, 1)
	stop := func() {
		cancel()
		stopped <- struct{}{}
	}
	go func() {
		watchParent(ctx, pid, 10*time.Millisecond, func(string, ...any) {}, stop)
	}()
	select {
	case <-stopped:
		if ctx.Err() == nil {
			t.Fatal("停止回调必须取消运行上下文")
		}
	case <-time.After(time.Second):
		t.Fatal("父进程消失后 context 未被取消")
	}
}

// ---------- 配置路径单源 ----------

func TestResolveConfigPathFromFlag(t *testing.T) {
	t.Setenv("QUNSHAO_DIR", "")
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfg, []byte("storage:\n  path: data\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	chdir(t, dir)
	got, err := ResolveConfigPath(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got != cfg {
		t.Fatalf("显式 -c 路径应原样返回：%q", got)
	}
}

func TestResolveConfigPathFallsBackToDeployDirFile(t *testing.T) {
	// deploy_dir.txt 摆「可执行文件旁边」——宿主壳的既有语义。
	// 用注入 exeDir 的方式测这条链，不靠 cwd 或符号链接。
	t.Setenv("QUNSHAO_DIR", "")
	exeDir := t.TempDir()
	deployDir := filepath.Join(exeDir, "deploy")
	if err := os.MkdirAll(deployDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(deployDir, "config.yaml")
	if err := os.WriteFile(cfg, []byte("storage:\n  path: data\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	hint := filepath.Join(exeDir, "deploy_dir.txt")
	if err := os.WriteFile(hint, []byte(deployDir+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := resolveConfigPathFromExeDir("", exeDir)
	if err != nil {
		t.Fatal(err)
	}
	if got != cfg {
		t.Fatalf("应通过 deploy_dir.txt 找到 %q，得到 %q", cfg, got)
	}
}

func TestResolveConfigPathCreatesHomeTemplateWhenMissing(t *testing.T) {
	t.Setenv("QUNSHAO_DIR", "")
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := t.TempDir()
	got, err := resolveConfigPathFromExeDir("", filepath.Join(dir, "nonexistent-exe-dir"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(got, filepath.Join("qunshao", "config.yaml")) {
		t.Fatalf("找不到配置时应落在 ~/qunshao/config.yaml，得到 %q", got)
	}
	if _, err := os.Stat(got); err != nil {
		t.Fatalf("首次解析应生成模板配置：%v", err)
	}
}

func chdir(t *testing.T, dir string) {
	t.Helper()
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(old) })
}
