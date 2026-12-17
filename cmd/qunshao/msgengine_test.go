package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/watsonagenda/groupsentinel/internal/config"
	"github.com/watsonagenda/groupsentinel/internal/msgengine"
)

const companionQQName = "qq"

func companionByQQName(t *testing.T, companions []config.AppCompanion) (config.AppCompanion, bool) {
	t.Helper()
	var found []config.AppCompanion
	for _, companion := range companions {
		if companion.Name == companionQQName {
			found = append(found, companion)
		}
	}
	if len(found) > 1 {
		t.Fatalf("app.companions 包含 %d 个 %s 条目，最多应为 1 个", len(found), companionQQName)
	}
	if len(found) == 0 {
		return config.AppCompanion{}, false
	}
	return found[0], true
}

func writeMsgEngineBundle(t *testing.T, source string) {
	t.Helper()
	if err := os.MkdirAll(source, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"package.json": `{"name":"qunshao-msgengine"}`,
		"napcat.mjs":   "// engine",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(source, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	manifest, err := json.Marshal(map[string]any{
		"schema":     1,
		"version":    "test-1",
		"digest":     "test-digest",
		"entry_file": "napcat.mjs",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "manifest.json"), manifest, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := msgengine.ValidateBundleSource(source); err != nil {
		t.Fatalf("消息引擎资源 fixture 无效：%v", err)
	}
}

func newQQAppFixture(t *testing.T, root string) string {
	t.Helper()
	qqApp := filepath.Join(root, "QQ.app")
	pkgDir := filepath.Join(qqApp, "Contents", "Resources", "app")
	container := filepath.Join(root, "Container", "Documents")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(container, 0o700); err != nil {
		t.Fatal(err)
	}
	pkg := filepath.Join(pkgDir, "package.json")
	if err := os.WriteFile(pkg, []byte(`{"name":"qq","main":"application.asar/app_launcher/index.js"}`), 0o640); err != nil {
		t.Fatal(err)
	}
	return qqApp
}

func writeTestConfig(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func newInstallRunner(t *testing.T, cfgPath, qqApp string) (*msgEngineRunner, *bytes.Buffer) {
	t.Helper()
	runner, err := newMsgEngineRunner(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	runner.paths = msgengine.Paths{
		QQAppDir:     qqApp,
		ContainerDir: filepath.Join(filepath.Dir(qqApp), "Container"),
		HomeDir:      filepath.Dir(qqApp),
	}
	output := &bytes.Buffer{}
	runner.output = output
	return runner, output
}

func installMsgEngine(t *testing.T, cfgPath, qqApp string) error {
	t.Helper()
	runner, _ := newInstallRunner(t, cfgPath, qqApp)
	return runner.run("install", &bytes.Buffer{})
}

func restoreMsgEngine(t *testing.T, cfgPath, qqApp string) error {
	t.Helper()
	runner, _ := newInstallRunner(t, cfgPath, qqApp)
	return runner.run("restore", &bytes.Buffer{})
}

func prepareResourceBundle(t *testing.T) {
	t.Helper()
	once.Do(func() {
		exeDir := filepath.Dir(testExecutablePath(t))
		source := filepath.Join(exeDir, msgengine.EngineDirName)
		writeMsgEngineBundle(t, source)
	})
}

var once sync.Once

func testExecutablePath(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

func TestMsgEngineInstallPersistsManagedQQCompanion(t *testing.T) {
	prepareResourceBundle(t)
	dir := t.TempDir()
	qqApp := newQQAppFixture(t, dir)
	cfgPath := filepath.Join(dir, "config.yaml")
	writeTestConfig(t, cfgPath, `
rules:
  group_allowlist: ["123456"]
sink:
  group_id: "654321"
source:
  access_token: "unit-test-access-token"
llm:
  provider: off
account:
  bot_qq: "987654"
app:
  companions:
    - name: other
      command: ["/bin/test-other"]
`)
	writeTestConfig(t, config.OverridesPathFor(cfgPath), `
app:
  open_browser: false
  restart:
    max_restarts: 7
`)
	if _, err := config.Load(cfgPath); err != nil {
		t.Fatal(err)
	}

	if err := installMsgEngine(t, cfgPath, qqApp); err != nil {
		t.Fatalf("首次安装失败：%v", err)
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	qq, ok := companionByQQName(t, cfg.App.Companions)
	if !ok {
		t.Fatal("首次安装后必须持久化 app.companions.qq")
	}
	command := filepath.Join(qqApp, "Contents", "MacOS", "QQ")
	wantCommand := []string{command, "--no-sandbox", "-q", "987654"}
	if len(qq.Command) != len(wantCommand) {
		t.Fatalf("受管 QQ 命令 = %#v，期望 %#v", qq.Command, wantCommand)
	}
	for i := range wantCommand {
		if qq.Command[i] != wantCommand[i] {
			t.Fatalf("受管 QQ 命令 = %#v，期望 %#v", qq.Command, wantCommand)
		}
	}
	if qq.Health != "onebot" {
		t.Fatalf("受管 QQ 健康检查 = %q，期望 onebot", qq.Health)
	}
	var keptOther bool
	for _, companion := range cfg.App.Companions {
		if companion.Name == "other" {
			keptOther = true
			if len(companion.Command) != 1 || companion.Command[0] != "/bin/test-other" {
				t.Fatalf("已有 other 伴随进程被改动：%#v", companion.Command)
			}
		}
	}
	if !keptOther {
		t.Fatal("安装不得删除 config.yaml 中已有的其他伴随进程")
	}
	if cfg.OpenBrowserEnabled() {
		t.Fatal("保存受管 qq 伴随进程时不得丢失 app.open_browser=false 覆盖")
	}
	if cfg.App.Restart.MaxRestarts != 7 {
		t.Fatalf("保存受管 qq 伴随进程时不得丢失 app.restart 覆盖，实际 %d", cfg.App.Restart.MaxRestarts)
	}
}

func TestMsgEngineInstallQQCompanionIsIdempotent(t *testing.T) {
	prepareResourceBundle(t)
	dir := t.TempDir()
	qqApp := newQQAppFixture(t, dir)
	cfgPath := filepath.Join(dir, "config.yaml")
	writeTestConfig(t, cfgPath, `
rules:
  group_allowlist: ["123456"]
sink:
  group_id: "654321"
source:
  access_token: "unit-test-access-token"
llm:
  provider: off
account:
  bot_qq: "987654"
`)

	for i := 0; i < 2; i++ {
		if err := installMsgEngine(t, cfgPath, qqApp); err != nil {
			t.Fatalf("第 %d 次安装失败：%v", i+1, err)
		}
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	qq, ok := companionByQQName(t, cfg.App.Companions)
	if !ok {
		t.Fatal("重复安装后受管 QQ 伴随进程不应消失")
	}
	wantCommand := []string{
		filepath.Join(qqApp, "Contents", "MacOS", "QQ"),
		"--no-sandbox",
		"-q",
		"987654",
	}
	if got := strings.Join(qq.Command, "\x00"); got != strings.Join(wantCommand, "\x00") {
		t.Fatalf("重复安装后受管 QQ 命令 = %#v，期望不重复追加", qq.Command)
	}
}

func TestMsgEngineInstallWritesOneBotConfigToQQContainer(t *testing.T) {
	prepareResourceBundle(t)
	dir := t.TempDir()
	qqApp := newQQAppFixture(t, dir)
	cfgPath := filepath.Join(dir, "config.yaml")
	writeTestConfig(t, cfgPath, `
rules:
  group_allowlist: ["123456"]
sink:
  group_id: "654321"
source:
  host: 127.0.0.1
  port: 8091
  access_token: "unit-test-access-token"
llm:
  provider: off
account:
  bot_qq: "987654"
`)

	if err := installMsgEngine(t, cfgPath, qqApp); err != nil {
		t.Fatalf("安装失败：%v", err)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}

	container := filepath.Join(dir, "Container")
	path := msgengine.OneBotConfigPath(msgengine.Paths{
		ContainerDir: container,
		HomeDir:      dir,
	})
	onebot, err := msgengine.ReadOneBotConfig(path)
	if err != nil {
		t.Fatalf("读取 QQ 容器内的连接配置失败：%v", err)
	}
	client := onebot.Network.WebSocketClients[0]
	if client.Token != cfg.Source.AccessToken {
		t.Fatalf("连接配置令牌与引擎配置不一致")
	}
	if client.URL != "ws://127.0.0.1:8091" {
		t.Fatalf("连接配置 URL = %q，期望 ws://127.0.0.1:8091", client.URL)
	}
	legacyPath := filepath.Join(dir, "Library", "Application Support", "QQ", "NapCat", "config", "onebot11.json")
	if _, err := os.Stat(legacyPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("连接配置不应写入普通用户目录：%v", err)
	}
}

func TestMsgEngineInstallDoesNotOverwriteUnmanagedQQCompanion(t *testing.T) {
	prepareResourceBundle(t)
	dir := t.TempDir()
	qqApp := newQQAppFixture(t, dir)
	cfgPath := filepath.Join(dir, "config.yaml")
	writeTestConfig(t, cfgPath, `
rules:
  group_allowlist: ["123456"]
sink:
  group_id: "654321"
source:
  access_token: "unit-test-access-token"
llm:
  provider: off
app:
  companions:
    - name: qq
      command: ["/usr/bin/custom-qq"]
`)

	packagePath := filepath.Join(qqApp, "Contents", "Resources", "app", "package.json")
	originalPackage, err := os.ReadFile(packagePath)
	if err != nil {
		t.Fatal(err)
	}
	err = installMsgEngine(t, cfgPath, qqApp)
	if err == nil {
		t.Fatal("已有同名非受管 qq 伴随进程时安装必须报错")
	}
	if !strings.Contains(err.Error(), "qq") || !strings.Contains(err.Error(), "伴随进程") {
		t.Fatalf("错误应说明 qq 伴随进程冲突，实际：%v", err)
	}

	cfg, loadErr := config.Load(cfgPath)
	if loadErr != nil {
		t.Fatal(loadErr)
	}
	qq, ok := companionByQQName(t, cfg.App.Companions)
	if !ok {
		t.Fatal("拒绝覆盖时不得删除已有 qq 伴随进程")
	}
	if len(qq.Command) != 1 || qq.Command[0] != "/usr/bin/custom-qq" {
		t.Fatalf("非受管 qq 命令被覆盖：%#v", qq.Command)
	}
	currentPackage, readErr := os.ReadFile(packagePath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(currentPackage) != string(originalPackage) {
		t.Fatal("伴随进程冲突必须在修改 QQ 入口前失败")
	}
}

func TestMsgEngineRestoreRemovesManagedQQCompanionAndPreservesOverrides(t *testing.T) {
	prepareResourceBundle(t)
	dir := t.TempDir()
	qqApp := newQQAppFixture(t, dir)
	cfgPath := filepath.Join(dir, "config.yaml")
	writeTestConfig(t, cfgPath, `
rules:
  group_allowlist: ["123456"]
sink:
  group_id: "654321"
source:
  access_token: "unit-test-access-token"
llm:
  provider: off
account:
  bot_qq: "987654"
app:
  companions:
    - name: other
      command: ["/bin/test-other"]
`)
	writeTestConfig(t, config.OverridesPathFor(cfgPath), `
app:
  open_browser: false
  restart:
    max_restarts: 7
`)

	if err := installMsgEngine(t, cfgPath, qqApp); err != nil {
		t.Fatal(err)
	}
	if err := restoreMsgEngine(t, cfgPath, qqApp); err != nil {
		t.Fatalf("还原失败：%v", err)
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := companionByQQName(t, cfg.App.Companions); ok {
		t.Fatal("还原后必须删除受管 qq 伴随进程，避免监督器再次拉起 QQ")
	}
	var keptOther bool
	for _, companion := range cfg.App.Companions {
		if companion.Name == "other" {
			keptOther = true
		}
	}
	if !keptOther {
		t.Fatal("还原不得删除其他伴随进程")
	}
	if cfg.OpenBrowserEnabled() || cfg.App.Restart.MaxRestarts != 7 {
		t.Fatal("还原不得丢失 config.overrides.yaml 中其他 app 配置")
	}
}
