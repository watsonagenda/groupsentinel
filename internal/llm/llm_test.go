package llm

import (
	"testing"

	"github.com/watsonagenda/groupsentinel/internal/model"
)

func TestParseVerdicts(t *testing.T) {
	msgs := []model.Message{{Seq: 1, Text: "漏洞价"}, {Seq: 2, Text: "天气"}}
	raw := "模型废话\n[{\"id\":1,\"importance\":3,\"category\":\"漏洞价\",\"reason\":\"真bug\"},\n{\"id\":2,\"importance\":2}]"
	got := ParseVerdicts(raw, msgs)
	if got[0].Importance != 3 || got[0].Category != "漏洞价" || got[0].Reason != "真bug" {
		t.Errorf("第一条判定不对：%+v", got[0])
	}
	if got[1].Importance != 2 {
		t.Errorf("第二条判定不对：%+v", got[1])
	}
}

func TestParseVerdictsFallback(t *testing.T) {
	msgs := []model.Message{{Seq: 7, Text: "x"}, {Seq: 8, Text: "y"}}
	for _, raw := range []string{"没有JSON", "{}", "[{\"id\":99}]"} {
		got := ParseVerdicts(raw, msgs)
		for _, v := range got {
			if v.Importance != 2 {
				t.Fatalf("raw=%q 应全部降级为2，得到 %d", raw, v.Importance)
			}
		}
	}
}

func TestOffClassifier(t *testing.T) {
	msgs := []model.Message{{Seq: 1}, {Seq: 2}}
	got, err := Off{}.Classify(nil, "", nil, msgs) //nolint:staticcheck // 测试里不需要 context
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range got {
		if v.Importance != 2 || v.By != "off" {
			t.Fatalf("off 判定器应全部进日报：%+v", v)
		}
	}
}
