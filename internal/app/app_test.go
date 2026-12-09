package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/watsonagenda/groupsentinel/internal/config"
)

func TestParseClock(t *testing.T) {
	cases := []struct {
	raw  string
		h, m int
		ok   bool
	}{
		{"21:00", 21, 0, true},
		{"9:05", 9, 5, true},
		{"0:0", 0, 0, true},
		{"24:00", 0, 0, false},
		{"12:60", 0, 0, false},
		{"abc", 0, 0, false},
		{"1200", 0, 0, false},
		{"", 0, 0, false},
	}
	for _, c := range cases {
		h, m, ok := parseClock(c.raw)
		if ok != c.ok || (ok && (h != c.h || m != c.m)) {
			t.Errorf("parseClock(%q) = %d:%d,%v，期望 %d:%d,%v", c.raw, h, m, ok, c.h, c.m, c.ok)
		}
	}
}

func TestShouldFireDigest(t *testing.T) {
	at := func(h, m int) time.Time {
		return time.Date(2026, 11, 28, h, m, 0, 0, time.UTC)
	}
	if !shouldFireDigest(at(21, 0), 21, 0, "") {
		t.Fatal("21:00 且今天没发过，应当发送")
	}
	if shouldFireDigest(at(21, 0), 21, 0, "2026-11-28") {
		t.Fatal("今天已发过，不应重复")
	}
	if !shouldFireDigest(at(21, 0), 21, 0, "2026-11-27") {
		t.Fatal("跨天（上次是昨天）应允许再发")
	}
	if shouldFireDigest(at(20, 59), 21, 0, "") {
		t.Fatal("差一分钟不应发送")
	}
	if shouldFireDigest(at(21, 1), 21, 0, "") {
		t.Fatal("过点不应补发")
	}
}

func TestExpandHome(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("无 home 目录")
	}
	cases := []struct{ in, base, want string }{
		{"", "/base", ""},
		{"~", "/base", home},
		{"~/x", "/base", filepath.Join(home, "x")},
		{"/abs/path", "/base", "/abs/path"},
		{"rel/dir", "/base", filepath.Join("/base", "rel/dir")},
		{"rel/dir", "", "rel/dir"},
	}
	for _, c := range cases {
		if got := expandHome(c.in, c.base); got != c.want {
			t.Errorf("expandHome(%q,%q)=%q，期望 %q", c.in, c.base, got, c.want)
		}
	}
}

func TestAppCompanions(t *testing.T) {
	on, off := true, false
	cfg := &config.Config{}
	cfg.Storage.Path = "data"
	cfg.App.Companions = []config.AppCompanion{
		{Name: "proxy", Command: []string{"node", "proxy.mjs"}, Dir: "~/px", Port: 8788, Enabled: &on},
		{Name: "disabled", Command: []string{"x"}, Enabled: &off},
	}
	comps, err := appCompanions(cfg, "/tmp/qs/config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(comps) != 1 {
		t.Fatalf("启用的伴随进程 = %d，期望 1", len(comps))
	}
	c := comps[0]
	if c.Name != "proxy" || c.Port != 8788 {
		t.Fatalf("条目内容不对：%+v", c)
	}
	if home, _ := os.UserHomeDir(); c.Dir != filepath.Join(home, "px") {
		t.Fatalf("dir 未展开 ~：%q", c.Dir)
	}
	if c.LogPath != filepath.Join("data", "app-logs", "proxy.log") {
		t.Fatalf("默认日志路径不对：%q", c.LogPath)
	}

	bad := &config.Config{}
	bad.App.Companions = []config.AppCompanion{{Name: "x", Command: []string{"a"}, Health: "nonsense"}}
	if _, err := appCompanions(bad, "/tmp/qs/config.yaml"); err == nil {
		t.Fatal("无效 health 应报错")
	}
	bad.App.Companions = []config.AppCompanion{
		{Name: "x", Command: []string{"a"}},
		{Name: "x", Command: []string{"b"}},
	}
	if _, err := appCompanions(bad, "/tmp/qs/config.yaml"); err == nil {
		t.Fatal("重复名称应报错")
	}
	bad.App.Companions = []config.AppCompanion{{Name: "x"}}
	if _, err := appCompanions(bad, "/tmp/qs/config.yaml"); err == nil {
		t.Fatal("缺少 command 应报错")
	}
	bad.App.Companions = []config.AppCompanion{{Command: []string{"a"}}}
	if _, err := appCompanions(bad, "/tmp/qs/config.yaml"); err == nil {
		t.Fatal("缺少 name 应报错")
	}
}
