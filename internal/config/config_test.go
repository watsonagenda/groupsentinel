package config

import (
	"os"
	"path/filepath"
	"testing"
)

const minimal = `
rules:
  group_allowlist: ["1"]
sink:
  group_id: "2"
llm:
  provider: off
`

func TestLoadMinimalAndDryRunDefault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(minimal), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Sink.DryRun {
		t.Fatal("dry_run 缺省应为 true（演练模式）")
	}
	if cfg.Source.Port != 8091 || cfg.LLM.Batch.MaxSize != 15 || cfg.Digest.Time != "21:00" {
		t.Fatalf("默认值不对：%+v", cfg)
	}
}

func TestExplicitDryRunFalse(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	body := "rules:\n  group_allowlist: [\"1\"]\nsink:\n  group_id: \"2\"\n  dry_run: false\nllm:\n  provider: off\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Sink.DryRun {
		t.Fatal("显式 dry_run: false 必须被保留，不能被缺省值覆盖")
	}
}

func TestLoadRejectsUnsafeConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("sink:\n  group_id: \"2\"\nllm:\n  provider: off\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("空的 group_allowlist 必须被拒绝")
	}
	bad := "rules:\n  group_allowlist: [\"1\"]\n  drop_patterns: [\"(\"]\nsink:\n  group_id: \"2\"\nllm:\n  provider: off\n"
	if err := os.WriteFile(path, []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("非法正则必须被拒绝")
	}
}

func TestOverridesPrecedence(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	base := "rules:\n  group_allowlist: [\"1\"]\nsink:\n  group_id: \"2\"\nllm:\n  provider: off\n"
	if err := os.WriteFile(path, []byte(base), 0o644); err != nil {
		t.Fatal(err)
	}
	ovBody := "rules:\n  group_allowlist: [\"10\", \"11\"]\nsink:\n  dry_run: false\n"
	if err := os.WriteFile(OverridesPathFor(path), []byte(ovBody), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Rules.GroupAllowlist) != 2 || cfg.Rules.GroupAllowlist[0] != "10" {
		t.Fatalf("覆盖层应优先于 config.yaml：%v", cfg.Rules.GroupAllowlist)
	}
	if cfg.Sink.DryRun {
		t.Fatal("覆盖层显式 dry_run: false 应生效")
	}
}

func TestOverridesAbsentDryRunKeepsTrue(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	base := "rules:\n  group_allowlist: [\"1\"]\nsink:\n  group_id: \"2\"\nllm:\n  provider: off\n"
	if err := os.WriteFile(path, []byte(base), 0o644); err != nil {
		t.Fatal(err)
	}
	// 覆盖层只改 LLM，不写 dry_run：默认仍必须是演练模式
	if _, err := SaveOverrides(path, &Overrides{LLM: &LLMOverride{Provider: strPtr("off")}}); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Sink.DryRun {
		t.Fatal("覆盖层缺 dry_run 时不得变成 false（红线）")
	}
}

func TestSaveOverridesRejectsInvalid(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	base := "rules:\n  group_allowlist: [\"1\"]\nsink:\n  group_id: \"2\"\nllm:\n  provider: off\n"
	if err := os.WriteFile(path, []byte(base), 0o644); err != nil {
		t.Fatal(err)
	}
	empty := []string{}
	if _, err := SaveOverrides(path, &Overrides{Rules: &RulesOverride{GroupAllowlist: &empty}}); err == nil {
		t.Fatal("空白名单必须被拒绝")
	}
	if _, err := os.Stat(OverridesPathFor(path)); !os.IsNotExist(err) {
		t.Fatal("校验失败时不得写入覆盖层文件")
	}
}

func TestEnvOverridesAPIKey(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	base := "rules:\n  group_allowlist: [\"1\"]\nsink:\n  group_id: \"2\"\nllm:\n  provider: openai_compatible\n  base_url: https://x\n  api_key: file-key\n  model: m\n"
	if err := os.WriteFile(path, []byte(base), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QUNSHAO_LLM_API_KEY", "env-key")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LLM.APIKey != "env-key" {
		t.Fatalf("环境变量应优先于文件：%q", cfg.LLM.APIKey)
	}
}

func TestLoadForSetupTreatsBlankLLMKeyAsMissing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	body := "rules:\n  group_allowlist: [\"1\"]\nsink:\n  group_id: \"2\"\n" +
		"source:\n  access_token: \"{{SECRET_nrfctohz}}\"\n" +
		"llm:\n  provider: openai_compatible\n  base_url: https://api.example.com/v1\n  api_key: \"   \"\n  model: test-model\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, missing, err := LoadForSetup(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) == 0 {
		t.Fatal("空白 API Key 必须报告为未配置")
	}
	if err := cfg.Validate(); err == nil {
		t.Fatal("空白 API Key 不得通过正式配置校验")
	}
}

func TestLoadForSetupTreatsMixedGroupPlaceholdersAsMissing(t *testing.T) {
	for _, groups := range []string{
		`["100200300","REPLACE_WITH_GROUP_ID"]`,
		`["100200300","   "]`,
	} {
		path := filepath.Join(t.TempDir(), "config.yaml")
		body := "rules:\n  group_allowlist: " + groups + "\n" +
			"sink:\n  group_id: \"100200301\"\n" +
			"source:\n  access_token: \"{{SECRET_nrfctohz}}\"\n" +
			"llm:\n  provider: off\n"
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		_, missing, err := LoadForSetup(path)
		if err != nil {
			t.Fatal(err)
		}
		if len(missing) != 1 || missing[0] != "rules.group_allowlist：要监控哪些群" {
			t.Fatalf("混合占位符或空白群号必须报白名单缺失：%q", missing)
		}
	}
}

func TestLoadForSetupTreatsSinkPlaceholderVariantsAsMissing(t *testing.T) {
	for _, sink := range []string{
		"REPLACE_WITH_SINK_GROUP",
		"replace_with_sink_group",
		"Replace_With_Sink_Group",
	} {
		path := filepath.Join(t.TempDir(), "config.yaml")
		body := "rules:\n  group_allowlist: [\"100200300\"]\n" +
			"sink:\n  group_id: \"" + sink + "\"\n" +
			"source:\n  access_token: \"{{SECRET_nrfctohz}}\"\n" +
			"llm:\n  provider: off\n"
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		_, missing, err := LoadForSetup(path)
		if err != nil {
			t.Fatal(err)
		}
		want := "sink.group_id：唯一的目标群"
		found := false
		for _, m := range missing {
			if m == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("目标群 %q 必须报告为未配置，实际缺失列表：%q", sink, missing)
		}
	}
}

// 占位符的大小写变体也必须算「没填完」：白名单与目标群走 REPLACE_ 前缀判断，
// 令牌这里若只做精确匹配，同一份配置会得出两种结论。
func TestLoadForSetupTreatsAccessTokenPlaceholderVariantsAsMissing(t *testing.T) {
	for _, token := range []string{
		"REPLACE_WITH_ACCESS_TOKEN",
		"Replace_With_Access_Token",
		"",
		"   ",
	} {
		path := filepath.Join(t.TempDir(), "config.yaml")
		body := "rules:\n  group_allowlist: [\"100200300\"]\n" +
			"sink:\n  group_id: \"100200301\"\n" +
			"source:\n  access_token: \"" + token + "\"\n" +
			"llm:\n  provider: off\n"
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		_, missing, err := LoadForSetup(path)
		if err != nil {
			t.Fatal(err)
		}
		want := "source.access_token：消息收发端访问令牌"
		found := false
		for _, m := range missing {
			if m == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("令牌 %q 必须报告为未配置，实际缺失列表：%q", token, missing)
		}
	}
}

func TestValidateRejectsTemplateTokenOnNonLoopbackSource(t *testing.T) {
	for _, token := range []string{
		"",
		"   ",
		"REPLACE_WITH_ACCESS_TOKEN",
		"Replace_With_Access_Token",
	} {
		cfg := &Config{
			Source: Source{Host: "192.168.1.10", AccessToken: token},
			Sink:   Sink{GroupID: "100200301", DryRun: true},
		}
		if err := cfg.Validate(); err == nil {
			t.Fatalf("非回环监听下的空值或模板令牌 %q 不得通过正式校验", token)
		}
	}
}

func TestValidateRejectsTemplateSinkGroup(t *testing.T) {
	for _, sink := range []string{
		"REPLACE_WITH_SINK_GROUP",
		"replace_with_sink_group",
		"Replace_With_Sink_Group",
	} {
		cfg := &Config{
			Rules:  Rules{GroupAllowlist: []string{"100200300"}},
			Sink:   Sink{GroupID: sink, DryRun: true},
			Source: Source{Host: "127.0.0.1"},
		}
		if err := cfg.Validate(); err == nil {
			t.Fatalf("空值或模板目标群 %q 不得通过正式校验", sink)
		}
	}
}

// 审查要求闸门跟配置走：模板目标群在进入正式校验时必须先回到演练，
// 否则普通 run / webui 首配模式里显式写出的 dry_run:false 可能先被装配。
func TestValidateForcesTemplateSinkDryRun(t *testing.T) {
	cfg := &Config{
		Rules:  Rules{GroupAllowlist: []string{"100200300"}},
		Sink:   Sink{GroupID: "REPLACE_WITH_SINK_GROUP", DryRun: false},
		Source: Source{Host: "127.0.0.1"},
	}
	if err := cfg.Validate(); err == nil {
		t.Fatal("模板目标群不得通过正式校验")
	}
	if !cfg.Sink.DryRun {
		t.Fatal("模板目标群经过校验边界必须强制回到演练模式")
	}
}

func TestLoadForSetupForcesTemplateSinkDryRun(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	body := "rules:\n  group_allowlist: [\"100200300\"]\n" +
		"sink:\n  group_id: \"REPLACE_WITH_SINK_GROUP\"\n  dry_run: false\n" +
		"source:\n  access_token: \"{{SECRET_nrfctohz}}\"\n" +
		"llm:\n  provider: off\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, missing, err := LoadForSetup(path)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Sink.DryRun {
		t.Fatal("首配加载模板目标群时必须强制回到演练模式")
	}
	found := false
	for _, m := range missing {
		if m == "sink.group_id：唯一的目标群" {
			found = true
		}
	}
	if !found {
		t.Fatalf("模板目标群必须报告为未配置，实际缺失列表：%q", missing)
	}
}

func TestValidateRejectsTemplateGroupPlaceholders(t *testing.T) {
	cfg := &Config{
		Rules:  Rules{GroupAllowlist: []string{"100200300", "replace_with_group_id"}},
		Sink:   Sink{GroupID: "100200301", DryRun: true},
		Source: Source{Host: "127.0.0.1"},
	}
	if err := cfg.Validate(); err == nil {
		t.Fatal("白名单中的模板占位符不得通过正式校验")
	}
}

func strPtr(s string) *string { return &s }
