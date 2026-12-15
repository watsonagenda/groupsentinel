package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/watsonagenda/groupsentinel/internal/app"
	"github.com/watsonagenda/groupsentinel/internal/config"
)

// TestInitTemplateLoads 保证 init 生成的模板本身能通过 config 校验：
// 用户拿到的第一份配置就是可加载的，剩下的只是替换占位符。
func TestInitTemplateLoads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(app.InitTemplate), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("init 模板必须能加载：%v", err)
	}
	if !cfg.Sink.DryRun {
		t.Fatal("模板应默认演练模式")
	}
	missing := cfg.MissingForSetup()
	if !slices.Contains(missing, "sink.group_id：唯一的目标群") {
		t.Fatal("模板目标群占位符必须按未配置处理")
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
