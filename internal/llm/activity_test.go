package llm

import (
	"strings"
	"testing"

	"github.com/watsonagenda/groupsentinel/internal/model"
)

func TestParseVerdictsActivityFields(t *testing.T) {
	raw := `[
		{"id":1,"importance":3,"category":"简单预约","reason":"预约即得","uncertain":false,"confidence":0.9,
		 "activity_kind":"reservation","effort":"low","fragment":false},
		{"id":2,"importance":2,"category":"补充","reason":"水多水多","activity_kind":"WEIRD","effort":"crazy","fragment":true}
	]`
	got := ParseVerdicts(raw, []model.Message{{Seq: 1, Text: "a"}, {Seq: 2, Text: "b"}})
	if len(got) != 2 {
		t.Fatalf("解析条数不对：%+v", got)
	}
	if got[0].ActivityKind != "reservation" || got[0].Effort != "low" || got[0].Fragment {
		t.Fatalf("合法活动字段解析错误：%+v", got[0])
	}
	if got[1].ActivityKind != "other" || got[1].Effort != "medium" || !got[1].Fragment {
		t.Fatalf("非法值应归一为 other/medium：%+v", got[1])
	}
}

func TestParseVerdictsMissingActivityFields(t *testing.T) {
	// 旧模型 / 兼容端点不返回新字段时必须兜底，不能污染转发策略。
	got := ParseVerdicts(`[{"id":1,"importance":3,"category":"x","reason":"y"}]`,
		[]model.Message{{Seq: 1}})
	if got[0].ActivityKind != "other" || got[0].Effort != "medium" || got[0].Fragment {
		t.Fatalf("缺失字段应兜底：%+v", got[0])
	}
}

func TestBuildUserPromptWithContext(t *testing.T) {
	prev := map[int64][]model.Message{
		5: {{Seq: 4, Text: "小宝盒活动来了，淘宝搜小宝盒"}},
	}
	out := buildUserPromptWithContext(nil,
		[]model.Message{{Seq: 5, GroupID: "g1", SenderID: "u1", Text: "水多水多"}}, prev)
	for _, want := range []string{"上文[4]", "小宝盒活动来了", "[5]", "水多水多"} {
		if !strings.Contains(out, want) {
			t.Fatalf("上下文 prompt 缺少 %q：\n%s", want, out)
		}
	}
}

func TestParseVerification(t *testing.T) {
	v, ok := ParseVerification("好的：\n```json\n{\"genuine\":true,\"confidence\":0.7,\"note\":\"官方活动页\",\"price_note\":\"同款常见价约30-50元\"}\n```")
	if !ok || !v.Genuine || v.Note != "官方活动页" || !strings.Contains(v.PriceNote, "30-50") {
		t.Fatalf("核实结果解析错误：ok=%v %+v", ok, v)
	}
	if _, ok := ParseVerification("没有 JSON"); ok {
		t.Fatal("无 JSON 应视为解析失败（fail-open）")
	}
	if _, ok := ParseVerification(`{"note":"缺少 genuine 字段"}`); ok {
		t.Fatal("缺少 genuine 字段应视为解析失败")
	}
	if v, ok := ParseVerification(`{"genuine":false}`); !ok || v.Genuine {
		t.Fatalf("genuine=false 应解析为存疑：ok=%v %+v", ok, v)
	}
}
