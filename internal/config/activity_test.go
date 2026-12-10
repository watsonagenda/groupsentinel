package config

import (
	"os"
	"path/filepath"
	"testing"
)

func writeCfg(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestNewSectionDefaults(t *testing.T) {
	cfg, err := Load(writeCfg(t, minimal))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.ActivityEnabled() || !cfg.ActivityPromoteEnabled() {
		t.Fatal("活动策略应默认启用")
	}
	if !cfg.ClusterEnabled() {
		t.Fatal("聚类应默认启用")
	}
	if cfg.VerifyEnabled() {
		t.Fatal("核实应默认关闭")
	}
	if cfg.Cluster.WindowSeconds != 600 {
		t.Fatalf("cluster.window_seconds 默认 600，得到 %d", cfg.Cluster.WindowSeconds)
	}
	if cfg.Activity.DedupMinutes == nil || *cfg.Activity.DedupMinutes != 360 {
		t.Fatalf("activity.dedup_minutes 默认 360，得到 %+v", cfg.Activity.DedupMinutes)
	}
	if cfg.Verify.MaxPerHour != 10 || cfg.Verify.DailyCap != 50 ||
		cfg.Verify.TimeoutSeconds != 12 || cfg.Verify.MaxResults != 5 {
		t.Fatalf("verify 默认值不对：%+v", cfg.Verify)
	}
	if cfg.LinkCheckEnabled() {
		t.Fatal("链接可达性检查应默认关闭")
	}
	if cfg.Verify.LinkCheck.MaxPerHour != 20 || cfg.Verify.LinkCheck.DailyCap != 100 ||
		cfg.Verify.LinkCheck.TimeoutSeconds != 5 {
		t.Fatalf("link_check 默认值不对：%+v", cfg.Verify.LinkCheck)
	}
}

const verifyBase = `
rules:
  group_allowlist: ["1"]
sink:
  group_id: "2"
llm:
  provider: off
`

func TestVerifyValidation(t *testing.T) {
	cases := []struct {
		name    string
		extra   string
		wantErr bool
	}{
		{"默认关闭不校验", "", false},
		{"缺 provider", "verify:\n  enabled: true\n  search:\n    api_key: k\n", true},
		{"provider 非法", "verify:\n  enabled: true\n  search:\n    provider: google\n    api_key: k\n", true},
		{"缺 api_key", "verify:\n  enabled: true\n  search:\n    provider: bocha\n", true},
		{"主模型 off 且无 verify.llm", "verify:\n  enabled: true\n  search:\n    provider: bocha\n    api_key: k\n", true},
		{"verify.llm 不完整", "verify:\n  enabled: true\n  search:\n    provider: bocha\n    api_key: k\n  llm:\n    base_url: https://x/v1\n", true},
		{"校验通过（verify.llm 完整）", "verify:\n  enabled: true\n  search:\n    provider: bocha\n    api_key: k\n  llm:\n    base_url: https://x/v1\n    api_key: k2\n    model: m\n", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Load(writeCfg(t, verifyBase+c.extra))
			if c.wantErr && err == nil {
				t.Fatal("应当报错但没有")
			}
			if !c.wantErr && err != nil {
				t.Fatalf("不应报错：%v", err)
			}
		})
	}
}

func TestLinkCheckValidation(t *testing.T) {
	base := verifyBase + `verify:
  enabled: true
  search:
    provider: bocha
    api_key: k
  llm:
    base_url: https://x/v1
    api_key: k2
    model: m
`
	cases := []struct {
		name    string
		extra   string
		wantErr bool
	}{
		{"默认关闭", "", false},
		{"合法开启", "  link_check:\n    enabled: true\n", false},
		{"超时过小", "  link_check:\n    enabled: true\n    timeout_seconds: -1\n", true},
		{"超时过大", "  link_check:\n    enabled: true\n    timeout_seconds: 31\n", true},
		{"小时额度非法", "  link_check:\n    enabled: true\n    max_per_hour: -1\n", true},
		{"日额度非法", "  link_check:\n    enabled: true\n    daily_cap: -1\n", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Load(writeCfg(t, base+c.extra))
			if (err != nil) != c.wantErr {
				t.Fatalf("err=%v, wantErr=%v", err, c.wantErr)
			}
		})
	}
}

func TestClusterWindowValidation(t *testing.T) {
	if _, err := Load(writeCfg(t, verifyBase+"cluster:\n  window_seconds: 10\n")); err == nil {
		t.Fatal("窗口过小应当报错")
	}
}

func TestActivityDedupValidation(t *testing.T) {
	cases := []struct {
		name    string
		value   string
		wantErr bool
	}{
		{"0 关闭", "0", false},
		{"10 分钟", "10", false},
		{"一周", "10080", false},
		{"负数", "-1", true},
		{"超过一周", "10081", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Load(writeCfg(t, verifyBase+"activity:\n  dedup_minutes: "+c.value+"\n"))
			if (err != nil) != c.wantErr {
				t.Fatalf("dedup_minutes=%s: err=%v, wantErr=%v", c.value, err, c.wantErr)
			}
		})
	}
}
