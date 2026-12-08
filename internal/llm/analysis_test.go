package llm

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestParseAnalysisTolerant(t *testing.T) {
	raw := "好的，分析如下：\n" +
		`{"profile":"关心截止日期","rules":[` +
		`{"kind":"regex","title":"截止","pattern":".*"},` +
		`{"kind":"drop","title":"广告","pattern":"广告","condition":"含广告词","exception":"含秒杀时保留"},` +
		`{"kind":"hint","title":"","description":""}],` +
		`"few_shots":[{"text":"明天截止","label":"重要"},{"text":""}]}` +
		"\n以上。"
	out, err := ParseAnalysis(raw, 12, 10)
	if err != nil {
		t.Fatalf("ParseAnalysis: %v", err)
	}
	if out.Profile != "关心截止日期" {
		t.Fatalf("画像 = %q", out.Profile)
	}
	if len(out.Rules) != 2 {
		t.Fatalf("空规则应被丢弃，剩 %d 条", len(out.Rules))
	}
	if out.Rules[0].Kind != "hint" || out.Rules[0].Pattern != "" {
		t.Fatalf("未知 kind 应归一为 hint 且清空正则：%+v", out.Rules[0])
	}
	if out.Rules[1].Kind != "drop" || out.Rules[1].Invalid {
		t.Fatalf("合法 drop 不应标 Invalid：%+v", out.Rules[1])
	}
	if out.Rules[1].Exception == "" {
		t.Fatalf("例外说明应保留")
	}
	if len(out.FewShots) != 1 || out.FewShots[0].Label != "重要" {
		t.Fatalf("few_shots 过滤不对：%+v", out.FewShots)
	}
}

func TestParseAnalysisNoJSON(t *testing.T) {
	if _, err := ParseAnalysis("抱歉，我无法完成。", 5, 5); err == nil {
		t.Fatalf("没有 JSON 时应报错")
	}
}

func TestParseAnalysisCapsAndInvalidPattern(t *testing.T) {
	raw := `{"profile":"p","rules":[` +
		`{"kind":"drop","title":"a","pattern":"("},` +
		`{"kind":"keep","title":"b","pattern":"b"}]}`
	out, err := ParseAnalysis(raw, 1, 0)
	if err != nil {
		t.Fatalf("ParseAnalysis: %v", err)
	}
	if len(out.Rules) != 1 {
		t.Fatalf("maxRules=1 应截断，得到 %d", len(out.Rules))
	}
	if !out.Rules[0].Invalid {
		t.Fatalf("无效正则应标 Invalid")
	}
}

func TestParseDraftJSONAndFallback(t *testing.T) {
	out := ParseDraft(`{"reply":"好的","proposals":[` +
		`{"kind":"DROP","title":"广告","pattern":"广告"},` +
		`{"kind":"hint","title":"截止","description":"截止日期要立刻转发"},` +
		`{"kind":"keep","title":"b","pattern":"b"},` +
		`{"kind":"keep","title":"c","pattern":"c"}]}`)
	if out.Reply != "好的" {
		t.Fatalf("reply = %q", out.Reply)
	}
	if len(out.Proposals) != 3 {
		t.Fatalf("提案应截到 3 条，得到 %d", len(out.Proposals))
	}
	if out.Proposals[0].Kind != "drop" {
		t.Fatalf("kind 应小写归一：%q", out.Proposals[0].Kind)
	}

	plain := ParseDraft("这不是 JSON，只是一段说明。")
	if !strings.Contains(plain.Reply, "不是 JSON") || len(plain.Proposals) != 0 {
		t.Fatalf("解析失败应降级为纯回复：%+v", plain)
	}
}

func TestOffAnalyzer(t *testing.T) {
	if _, err := (OffAnalyzer{}).Analyze(context.Background(), AnalysisInput{}); !errors.Is(err, ErrProviderOff) {
		t.Fatalf("Analyze 应报 ErrProviderOff，得到 %v", err)
	}
	if _, err := (OffAnalyzer{}).DraftRules(context.Background(), DraftRequest{}); !errors.Is(err, ErrProviderOff) {
		t.Fatalf("DraftRules 应报 ErrProviderOff，得到 %v", err)
	}
}
