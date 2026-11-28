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
