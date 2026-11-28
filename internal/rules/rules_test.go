package rules

import (
	"testing"

	"github.com/watsonagenda/groupsentinel/internal/model"
)

func TestEvaluateOrder(t *testing.T) {
	e, err := New([]string{"g1"}, []string{"限地区"}, []string{"免费领"}, []string{"bad"}, []string{"vip"})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		msg  model.Message
		want string
	}{
		{"群外", model.Message{GroupID: "g2", SenderID: "s", Text: "免费领"}, "group_allowlist"},
		{"白名单发送者", model.Message{GroupID: "g1", SenderID: "vip", Text: "限地区"}, "sender_whitelist"},
		{"黑名单发送者", model.Message{GroupID: "g1", SenderID: "bad", Text: "免费领"}, "sender_blacklist"},
		{"关注规则", model.Message{GroupID: "g1", SenderID: "s", Text: "今天免费领"}, "keep_pattern"},
		{"忽略规则", model.Message{GroupID: "g1", SenderID: "s", Text: "仅限 限地区 用户可领"}, "drop_pattern"},
		{"默认送模型", model.Message{GroupID: "g1", SenderID: "s", Text: "今天天气不错"}, "default"},
	}
	for _, c := range cases {
		if got := e.Evaluate(c.msg); got.Rule != c.want {
			t.Errorf("%s: 命中 %q，期望 %q", c.name, got.Rule, c.want)
		}
	}
}

func TestAddExtra(t *testing.T) {
	e, err := New([]string{"g1"}, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.AddExtra("drop", "拉人头"); err != nil {
		t.Fatal(err)
	}
	if got := e.Evaluate(model.Message{GroupID: "g1", Text: "拉人头活动"}); got.Rule != "drop_pattern" {
		t.Fatalf("动态规则未生效：%+v", got)
	}
	if err := e.AddExtra("drop", "("); err == nil {
		t.Fatal("非法正则应当报错")
	}
}
