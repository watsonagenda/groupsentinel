package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/watsonagenda/groupsentinel/internal/model"
)

func TestClientClassifyRejectsEmptyBaseURL(t *testing.T) {
	c := NewClient("", "key", "m", time.Second)
	if _, err := c.Classify(context.Background(), "", nil,
		[]model.Message{{Seq: 1, Text: "x"}}); err == nil {
		t.Fatal("空 base_url 应在 Classify 时报错，而不是静默重试")
	}
}

func TestClientClassifyHappyPath(t *testing.T) {
	var gotAuth, gotModel string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		data, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(data, &gotBody)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"content":"[{\"id\":11,\"importance\":3,\"category\":\"漏洞价\",\"reason\":\"真bug\"}]"}}]}`)
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "key123", "test-model", 5*time.Second)
	msgs := []model.Message{{Seq: 11, Text: "某群 漏洞价"}}
	got, err := c.Classify(context.Background(), "画像：我爱测试",
		[]Example{{Text: "免收", Label: "重要"}}, msgs)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Importance != 3 || got[0].Category != "漏洞价" || got[0].Reason != "真bug" {
		t.Fatalf("判定解析不对：%+v", got[0])
	}
	if gotAuth != "Bearer key123" {
		t.Fatalf("鉴权头不对：%q", gotAuth)
	}
	gotModel, _ = gotBody["model"].(string)
	if gotModel != "test-model" {
		t.Fatalf("模型名不对：%q", gotModel)
	}
	if temp, ok := gotBody["temperature"].(float64); !ok || temp != 0.2 {
		t.Fatalf("temperature 应为 0.2，得到 %v", gotBody["temperature"])
	}
	messages, ok := gotBody["messages"].([]any)
	if !ok || len(messages) != 2 {
		t.Fatalf("messages 结构不对：%v", gotBody["messages"])
	}
	sys, _ := messages[0].(map[string]any)
	if sys["role"] != "system" || !strings.Contains(sys["content"].(string), "画像：我爱测试") {
		t.Fatalf("system 消息缺少画像：%v", sys)
	}
	user, _ := messages[1].(map[string]any)
	userText, _ := user["content"].(string)
	if !strings.Contains(userText, "免收") {
		t.Fatal("用户消息应包含 few-shot 样本")
	}
	for _, want := range []string{"[11]", "某群", "漏洞价"} {
		if !strings.Contains(userText, want) {
			t.Fatalf("用户消息缺少 %q：%s", want, userText)
		}
	}
}

func TestClassifyEmptyBatchMakesNoRequest(t *testing.T) {
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hit = true
		fmt.Fprint(w, `{"choices":[]}`)
	}))
	defer srv.Close()
	client := NewClient(srv.URL, "k", "m", 5*time.Second)
	got, err := client.Classify(context.Background(), "", nil, nil)
	if err != nil || got != nil {
		t.Fatalf("空批次应直接返回 nil,nil：%v %v", got, err)
	}
	if hit {
		t.Fatal("空批次不应发出 HTTP 请求")
	}
}

func TestClientClassifyErrorPaths(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
	}{
		{"上游500", 500, "upstream boom"},
		{"非法JSON", 200, "not json at all"},
		{"空choices", 200, `{"choices":[]}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(c.status)
				fmt.Fprint(w, c.body)
			}))
			defer srv.Close()
			client := NewClient(srv.URL, "k", "m", 5*time.Second)
			_, err := client.Classify(context.Background(), "", nil,
				[]model.Message{{Seq: 1, Text: "x"}})
			if err == nil {
				t.Fatal("该场景应返回错误")
			}
		})
	}
}

func TestClientClassifyContextCancel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(2 * time.Second)
		fmt.Fprint(w, `{"choices":[]}`)
	}))
	defer srv.Close()
	client := NewClient(srv.URL, "k", "m", 5*time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // 立即取消
	if _, err := client.Classify(ctx, "", nil, []model.Message{{Seq: 1, Text: "x"}}); err == nil {
		t.Fatal("已取消的 context 应使请求失败")
	}
}

func TestBuildUserPromptShape(t *testing.T) {
	out := buildUserPrompt(
		[]Example{{Text: "截止提醒", Label: "重要"}, {Text: "广告", Label: "不重要"}},
		[]model.Message{{Seq: 5, GroupID: "g1", SenderName: "张三", Text: "晚上维护"}},
	)
	for _, want := range []string{"用户判定[重要]", "截止提醒", "用户判定[不重要]", "[5]", "g1", "张三", "晚上维护"} {
		if !strings.Contains(out, want) {
			t.Fatalf("prompt 缺少 %q：\n%s", want, out)
		}
	}
}
