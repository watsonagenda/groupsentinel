package onebot

import (
	"encoding/json"
	"testing"
)

func TestExtractText(t *testing.T) {
	cases := []struct {
		name string
		ev   Event
		want string
	}{
		{
			"消息段",
			Event{Message: json.RawMessage(`[{"type":"text","data":{"text":"你好"}},{"type":"image","data":{}},{"type":"at","data":{"qq":"1"}}]`)},
			"你好[图片]@",
		},
		{
			"纯文本",
			Event{Message: json.RawMessage(`"直接文本"`)},
			"直接文本",
		},
		{
			"CQ码回退",
			Event{Message: json.RawMessage("null"), RawMessage: "[CQ:image,file=x] 图"},
			"图",
		},
	}
	for _, c := range cases {
		if got := ExtractText(c.ev); got != c.want {
			t.Errorf("%s: 得到 %q，期望 %q", c.name, got, c.want)
		}
	}
}
