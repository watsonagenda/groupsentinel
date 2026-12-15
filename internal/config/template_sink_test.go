package config

import "testing"

func TestForceTemplateSinkSafetyForcesDryRun(t *testing.T) {
	for _, sink := range []string{
		"REPLACE_WITH_SINK_GROUP",
		"replace_with_sink_group",
		"",
		"   ",
	} {
		cfg := &Config{
			Rules: Rules{GroupAllowlist: []string{"100200300"}},
			Sink:  Sink{GroupID: sink, DryRun: false},
		}
		cfg.forceTemplateSinkSafety()
		if !cfg.Sink.DryRun {
			t.Fatalf("模板目标群 %q 必须强制演练", sink)
		}
	}
}

func TestForceTemplateSinkSafetyKeepsRealSinkDryRun(t *testing.T) {
	cfg := &Config{
		Rules: Rules{GroupAllowlist: []string{"100200300"}},
		Sink:  Sink{GroupID: "100200301", DryRun: false},
	}
	cfg.forceTemplateSinkSafety()
	if cfg.Sink.DryRun {
		t.Fatal("真实目标群的显式 dry_run 不得被模板安全闸门改写")
	}
}
