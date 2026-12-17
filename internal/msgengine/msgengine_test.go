package msgengine

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fixture struct {
	home         string
	qqApp        string
	container    string
	engineSource string
	pkg          string
	loader       string
	engine       string
	backup       string
	state        string
}

func newFixture(t *testing.T, mainPath string) fixture {
	t.Helper()
	home := t.TempDir()
	qqApp := filepath.Join(home, "Applications", "QQ.app")
	container := filepath.Join(home, "Library", "Containers", "com.tencent.qq", "Data")
	pkgDir := filepath.Join(qqApp, "Contents", "Resources", "app")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	documents := filepath.Join(container, "Documents")
	if err := os.MkdirAll(documents, 0o700); err != nil {
		t.Fatal(err)
	}
	pkg := filepath.Join(pkgDir, "package.json")
	raw := `{"name":"qq","main":"` + strings.ReplaceAll(mainPath, `\`, `\\`) + `","buildVersion":55173}`
	if err := os.WriteFile(pkg, []byte(raw), 0o640); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(home, "bundle")
	engineSource := filepath.Join(source, engineDirName)
	if err := os.MkdirAll(engineSource, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(engineSource, loaderEntryFile), []byte("// engine"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(engineSource, "package.json"), []byte(`{"name":"qunshao-msgengine"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := Manifest{Schema: 1, Version: "4.18.42-qs.0", Digest: "digest-a", EntryFile: loaderEntryFile}
	rawManifest, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(engineSource, manifestName), rawManifest, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateBundleSource(engineSource); err != nil {
		t.Fatalf("bundle fixture invalid: %v", err)
	}
	return fixture{
		home:         home,
		qqApp:        qqApp,
		container:    container,
		engineSource: engineSource,
		pkg:          pkg,
		loader:       filepath.Join(documents, loaderName),
		engine:       filepath.Join(documents, engineDirName),
		backup:       filepath.Join(documents, backupName),
		state:        filepath.Join(documents, engineDirName, stateName),
	}
}

func fixturePaths(f fixture) Paths {
	return Paths{QQAppDir: f.qqApp, ContainerDir: f.container, HomeDir: f.home}
}

func mustSource(t *testing.T, f fixture) InstallSource {
	t.Helper()
	src, err := ValidateBundleSource(f.engineSource)
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func installFixture(t *testing.T, f fixture, now time.Time) State {
	t.Helper()
	st, err := Install(Options{Paths: fixturePaths(f), Source: mustSource(t, f), Now: now})
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func readState(t *testing.T, path string) State {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var st State
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	return st
}

func TestMsgEngineInstallFresh(t *testing.T) {
	f := newFixture(t, "./application.asar/app_launcher/index.js")
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	st := installFixture(t, f, now)

	if st.Version != "4.18.42-qs.0" || st.SourceDigest != "digest-a" || !st.Restorable {
		t.Fatalf("unexpected install state: %#v", st)
	}
	if got := readState(t, f.state); got.InstalledAt != now {
		t.Fatalf("persisted installed_at = %s, want %s", got.InstalledAt, now)
	}
	raw, err := os.ReadFile(f.pkg)
	if err != nil {
		t.Fatal(err)
	}
	var pkg struct {
		Main string `json:"main"`
	}
	if err := json.Unmarshal(raw, &pkg); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(pkg.Main, "../../../..") || !strings.HasSuffix(pkg.Main, "/"+loaderName) {
		t.Fatalf("unexpected patched main: %q", pkg.Main)
	}
	if _, err := os.Stat(f.loader); err != nil {
		t.Fatalf("loader missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.engine, "package.json")); err != nil {
		t.Fatalf("payload missing: %v", err)
	}
	sourceInfo, err := os.Stat(f.engineSource)
	if err != nil {
		t.Fatal(err)
	}
	installedInfo, err := os.Stat(f.engine)
	if err != nil {
		t.Fatal(err)
	}
	if installedInfo.Mode().Perm() != sourceInfo.Mode().Perm() {
		t.Fatalf("installed payload mode = %v, want %v", installedInfo.Mode().Perm(), sourceInfo.Mode().Perm())
	}
}

func TestMsgEngineInstallIdempotent(t *testing.T) {
	f := newFixture(t, "./application.asar/app_launcher/index.js")
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	first := installFixture(t, f, now)
	second, err := Install(Options{Paths: fixturePaths(f), Source: mustSource(t, f), Now: now.Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if second.InstalledAt != first.InstalledAt || second.SourceDigest != first.SourceDigest {
		t.Fatalf("idempotent install changed state: %#v", second)
	}
	if got := readState(t, f.state); got.InstalledAt != first.InstalledAt {
		t.Fatalf("idempotent install rewrote state")
	}
}

func TestMsgEngineInstallVersionChange(t *testing.T) {
	f := newFixture(t, "./application.asar/app_launcher/index.js")
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	original, err := os.ReadFile(f.pkg)
	if err != nil {
		t.Fatal(err)
	}
	installFixture(t, f, now)
	if err := os.WriteFile(filepath.Join(f.engineSource, manifestName), []byte(
		`{"schema":1,"version":"4.18.42-qs.1","digest":"digest-b","entry_file":"napcat.mjs"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	src, err := ValidateBundleSource(f.engineSource)
	if err != nil {
		t.Fatal(err)
	}
	st, err := Install(Options{Paths: fixturePaths(f), Source: src, Now: now.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if st.Version != "4.18.42-qs.1" || st.SourceDigest != "digest-b" {
		t.Fatalf("unexpected upgraded state: %#v", st)
	}
	if got := readState(t, f.state); got.OriginalMain != "./application.asar/app_launcher/index.js" {
		t.Fatalf("upgrade lost original main: %#v", got)
	}
	upgraded := readState(t, f.state)
	if upgraded.InstalledAt.IsZero() {
		t.Fatal("upgrade from pre-1 state must preserve or repair installed_at")
	}
	backup, err := os.ReadFile(f.backup)
	if err != nil {
		t.Fatal(err)
	}
	if string(backup) != string(original) {
		t.Fatalf("upgrade overwrote original backup")
	}
	if _, err := os.Stat(filepath.Join(f.engine, "package.json")); err != nil {
		t.Fatalf("upgraded payload missing: %v", err)
	}
}

func TestMsgEngineRestore(t *testing.T) {
	f := newFixture(t, "./application.asar/app_launcher/index.js")
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	original, err := os.ReadFile(f.pkg)
	if err != nil {
		t.Fatal(err)
	}
	installFixture(t, f, now)
	if _, err := Restore(fixturePaths(f)); err != nil {
		t.Fatal(err)
	}
	restored, err := os.ReadFile(f.pkg)
	if err != nil {
		t.Fatal(err)
	}
	if string(restored) != string(original) {
		t.Fatalf("restore changed package bytes")
	}
	if _, err := os.Stat(f.loader); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("loader still exists after restore: %v", err)
	}
	if _, err := os.Stat(f.engine); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("engine still exists after restore: %v", err)
	}
	if _, err := os.Stat(f.backup); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("backup still exists after restore: %v", err)
	}
}

func TestMsgEngineRestoreAfterQQUpgrade(t *testing.T) {
	f := newFixture(t, "./application.asar/app_launcher/index.js")
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	installFixture(t, f, now)
	if err := os.WriteFile(f.pkg, []byte(`{"name":"qq-new","main":"./new-entry/index.js"}`), 0o640); err != nil {
		t.Fatal(err)
	}
	st, err := Restore(fixturePaths(f))
	if !errors.Is(err, ErrQQUpgraded) {
		t.Fatalf("restore error = %v, want ErrQQUpgraded", err)
	}
	if st.Installed {
		t.Fatalf("returned state must be uninstalled")
	}
	if _, err := os.Stat(f.loader); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("loader still exists after upgrade restore: %v", err)
	}
	raw, err := os.ReadFile(f.pkg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "new-entry") {
		t.Fatalf("QQ upgrade package was overwritten by old backup: %s", raw)
	}
	if _, err := os.Stat(f.backup); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("backup must be removed after accepted QQ upgrade: %v", err)
	}
}

func TestMsgEngineInstallRejectsExternalPackageChange(t *testing.T) {
	f := newFixture(t, "./application.asar/app_launcher/index.js")
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	installFixture(t, f, now)
	if err := os.WriteFile(f.pkg, []byte(`{"name":"qq","main":"./external.js"}`), 0o640); err != nil {
		t.Fatal(err)
	}
	_, err := Install(Options{Paths: fixturePaths(f), Source: mustSource(t, f), Now: now})
	if err == nil || !strings.Contains(err.Error(), "外部修改") {
		t.Fatalf("install error = %v, want external modification error", err)
	}
}

func TestMsgEngineInstallRecoversFreshBackup(t *testing.T) {
	f := newFixture(t, "./application.asar/app_launcher/index.js")
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	source := mustSource(t, f)
	original, err := os.ReadFile(f.pkg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.backup, original, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(f.engineSource, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(f.engineSource, 0o755) })
	if _, err := Install(Options{Paths: fixturePaths(f), Source: source, Now: now}); err == nil ||
		!strings.Contains(err.Error(), "复制消息引擎失败") {
		t.Fatalf("install error = %v, want payload copy failure", err)
	}
	if err := os.Chmod(f.engineSource, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f.backup); err != nil {
		t.Fatalf("crash recovery backup missing: %v", err)
	}
	if _, err := os.Stat(f.state); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed install must not write state: %v", err)
	}
	st, err := Install(Options{Paths: fixturePaths(f), Source: source, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if !st.Restorable || st.OriginalMain != "./application.asar/app_launcher/index.js" {
		t.Fatalf("unexpected recovered install state: %#v", st)
	}
	if _, err := os.Stat(f.backup); err != nil {
		t.Fatalf("recovered install must keep restore backup: %v", err)
	}
}

func TestMsgEngineInstallRejectsForeignFreshBackup(t *testing.T) {
	f := newFixture(t, "./application.asar/app_launcher/index.js")
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	if err := os.WriteFile(f.backup, []byte(`{"name":"other-tool","main":"./other.js"}`), 0o640); err != nil {
		t.Fatal(err)
	}
	_, err := Install(Options{Paths: fixturePaths(f), Source: mustSource(t, f), Now: now})
	if err == nil || !strings.Contains(err.Error(), "备份已存在") {
		t.Fatalf("install error = %v, want foreign backup rejection", err)
	}
}

func TestOneBotConfigRoundTrip(t *testing.T) {
	value, err := OneBotConfigFor(Config{Token: "round-trip-token", Host: "127.0.0.1"}, "127.0.0.1", 8091)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "onebot11.json")
	if err := WriteOneBotConfig(path, value); err != nil {
		t.Fatal(err)
	}
	read, err := ReadOneBotConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if read.Network.WebSocketClients[0].URL != "ws://127.0.0.1:8091" {
		t.Fatalf("unexpected URL: %s", read.Network.WebSocketClients[0].URL)
	}
	if read.Network.WebSocketClients[0].Token != "round-trip-token" {
		t.Fatal("token was not preserved")
	}
}

func TestValidateBundleSourceRequiresDigest(t *testing.T) {
	f := newFixture(t, "./app.js")
	if err := os.WriteFile(filepath.Join(f.engineSource, manifestName), []byte(
		`{"schema":1,"version":"4.18.42-qs.0","entry_file":"napcat.mjs"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateBundleSource(f.engineSource); err == nil {
		t.Fatal("manifest without digest must be rejected")
	}
}
