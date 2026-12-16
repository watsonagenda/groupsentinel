package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/watsonagenda/groupsentinel/internal/app"
	"github.com/watsonagenda/groupsentinel/internal/config"
)

// TestInitTemplateLoads 保证 init 生成的模板能被首次配置加载器打开，
// 并明确列出待替换项；严格校验必须等占位符替换后才通过。
func TestInitTemplateLoads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(app.InitTemplate), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, missing, err := config.LoadForSetup(path)
	if err != nil {
		t.Fatalf("init 模板必须能被首次配置加载器打开：%v", err)
	}
	for _, want := range []string{
		"rules.group_allowlist：要监控哪些群",
		"sink.group_id：唯一的目标群",
		"source.access_token：消息收发端访问令牌",
	} {
		found := false
		for _, got := range missing {
			if got == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("init 模板必须报告缺失项 %q，实际：%q", want, missing)
		}
	}
	if !cfg.Sink.DryRun {
		t.Fatal("模板应默认演练模式")
	}
	if len(cfg.Rules.GroupAllowlist) != 1 || cfg.Rules.GroupAllowlist[0] != "REPLACE_WITH_GROUP_ID" {
		t.Fatalf("模板应带占位群号：%v", cfg.Rules.GroupAllowlist)
	}
	if cfg.LLM.Provider != "off" {
		t.Fatalf("模板默认应为 off，避免用户没填 key 就调模型：%q", cfg.LLM.Provider)
	}
	if !strings.Contains(app.InitTemplate, "REPLACE_WITH_SINK_GROUP") {
		t.Fatal("模板应提示替换目标群")
	}
	if !strings.Contains(app.InitTemplate, "REPLACE_WITH_ACCESS_TOKEN") {
		t.Fatal("模板应带随机 token 占位（init 时替换）")
	}
	if !strings.Contains(app.InitTemplate, "webui:") || !strings.Contains(app.InitTemplate, "train:") {
		t.Fatal("模板应包含 webui / train 配置节")
	}
	if cfg.Source.AccessToken != "REPLACE_WITH_ACCESS_TOKEN" {
		t.Fatalf("模板 token 占位不对：%q", cfg.Source.AccessToken)
	}
	if cfg.WebUI.Port != 8092 || cfg.Train.TargetCount != 400 || cfg.Train.MinConfirmed != 30 {
		t.Fatalf("webui/train 默认值不对：%+v %+v", cfg.WebUI, cfg.Train)
	}
	if cfg.Activity.DedupMinutes == nil || *cfg.Activity.DedupMinutes != 360 {
		t.Fatalf("activity.dedup_minutes 模板默认应为 360：%+v", cfg.Activity.DedupMinutes)
	}
	if cfg.LinkCheckEnabled() {
		t.Fatal("链接可达性检查模板应默认关闭")
	}
}
