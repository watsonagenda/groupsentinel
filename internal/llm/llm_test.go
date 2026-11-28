package llm

import (
	"strings"
	"unicode/utf8"
	"testing"

	"github.com/watsonagenda/groupsentinel/internal/model"
)

// TestCleanRegression 守护一个真实事故：按"原始长度-300"对裁掉空白后的字符串切片，
// 遇到 mostly 空格且超过 300 字节的消息会直接 panic。
func TestCleanRegression(t *testing.T) {
	noPanic := func(name, text string) string {
		t.Helper()
		var out string
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("%s: clean panic: %v", name, r)
				}
			}()
			out = clean(text)
		}()
		return out
	}
	got := noPanic("纯空格", strings.Repeat(" ", 299)+"x"+strings.Repeat(" ", 5))
	if got != "x" {
		t.Fatalf("纯空格应被压成单个字符，得到 %q", got)
	}

	long := strings.Repeat("啊", 400) + "尾" // 1200+ 字节、401 rune
	out := noPanic("多字节", long)
	if !utf8.ValidString(out) {
		t.Fatal("截断后不是合法 UTF-8")
	}
	if n := utf8.RuneCountInString(out); n != 300 {
		t.Fatalf("应按 rune 截到 300，得到 %d", n)
	}

	got2 := noPanic("空白折叠", "  a \n\t b  ")
	if got2 != "a b" {
		t.Fatalf("空白应折叠为单空格，得到 %q", got2)
	}
}

func TestParseVerdictsTruncatesFields(t *testing.T) {
	longCat := strings.Repeat("分", 30)
	longReason := strings.Repeat("由", 60)
	raw := `[{"id":1,"importance":3,"category":"` + longCat + `","reason":"` + longReason + `"}]`
	got := ParseVerdicts(raw, []model.Message{{Seq: 1, Text: "x"}})
	if n := utf8.RuneCountInString(got[0].Category); n != 12 {
		t.Fatalf("category 应截到 12 rune，得到 %d", n)
	}
	if n := utf8.RuneCountInString(got[0].Reason); n != 40 {
		t.Fatalf("reason 应截到 40 rune，得到 %d", n)
	}
	if !utf8.ValidString(got[0].Category) || !utf8.ValidString(got[0].Reason) {
		t.Fatal("截断破坏了 UTF-8")
	}
}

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

func TestParseVerdictsTypeTolerance(t *testing.T) {
	msgs := []model.Message{{Seq: 1, Text: "a"}, {Seq: 2, Text: "b"}, {Seq: 3, Text: "c"}}
	// id/importance 以字符串给出；importance 越界应被夹到 2；未知 id 不该插队
	raw := `[{"id":"1","importance":"3"},{"id":2,"importance":9},{"id":99,"importance":1}]`
	got := ParseVerdicts(raw, msgs)
	if got[0].Importance != 3 {
		t.Fatalf("字符串 id/importance 应能解析：%+v", got[0])
	}
	if got[1].Importance != 2 {
		t.Fatalf("越界 importance 应夹到 2：%+v", got[1])
	}
	if got[2].Importance != 2 {
		t.Fatalf("缺失条目应降级 2：%+v", got[2])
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
