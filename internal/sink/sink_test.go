package sink

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/watsonagenda/groupsentinel/internal/llm"
	"github.com/watsonagenda/groupsentinel/internal/model"
)

type fakeSender struct {
	mu   sync.Mutex
	sent []string
}

func (f *fakeSender) SendGroupText(_ context.Context, group, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, group+"|"+text)
	return nil
}

func TestDryRunDoesNotConsumeQuota(t *testing.T) {
	fs := &fakeSender{}
	sk := &Sink{GroupID: "g", DryRun: true, MaxPerHour: 2, DailyCap: 2, Sender: fs,
		Log: func(string, ...any) {}}
	msg := model.Message{Text: "x"}
	v := llm.Verdict{Importance: 3, Reason: "r"}
	for i := 0; i < 5; i++ {
		if err := sk.Forward(context.Background(), msg, v); err != nil {
			t.Fatal(err)
		}
	}
	if len(fs.sent) != 0 {
		t.Fatalf("dry_run 不应发送，得到 %v", fs.sent)
	}
	// 演练 5 次后关掉 dry_run，配额应仍然充足
	sk.DryRun = false
	for i := 0; i < 2; i++ {
		if err := sk.Forward(context.Background(), msg, v); err != nil {
			t.Fatal(err)
		}
	}
	if len(fs.sent) != 2 {
		t.Fatalf("dry_run 不应占用配额，得到 %d 条", len(fs.sent))
	}
}

func TestTemplateSinkAlwaysRunsDry(t *testing.T) {
	fs := &fakeSender{}
	sk := &Sink{GroupID: "REPLACE_WITH_SINK_GROUP", MaxPerHour: 2, DailyCap: 2, Sender: fs,
		Log: func(string, ...any) {}}
	sk.GuardTemplateSink = true
	sk.SetDryRun(false)

	if !sk.DryRunEnabled() {
		t.Fatal("模板目标群必须始终保持在演练模式")
	}
}

func TestHourlyLimit(t *testing.T) {
	fs := &fakeSender{}
	sk := &Sink{GroupID: "g", DryRun: false, MaxPerHour: 2, DailyCap: 100, Sender: fs,
		Log: func(string, ...any) {}}
	msg := model.Message{Text: "x"}
	v := llm.Verdict{Importance: 3}
	for i := 0; i < 5; i++ {
		if err := sk.Forward(context.Background(), msg, v); err != nil {
			t.Fatal(err)
		}
	}
	if len(fs.sent) != 2 {
		t.Fatalf("每小时上限 2，实际发了 %d", len(fs.sent))
	}
}

func TestFormat(t *testing.T) {
	msg := model.Message{GroupID: "g1", SenderName: "张三", Text: strings.Repeat("内容", 100)}
	out := Format(msg, llm.Verdict{Importance: 3, Reason: "截止时间临近"})
	for _, want := range []string{"【群哨】", "g1", "张三", "截止时间临近", "内容"} {
		if !strings.Contains(out, want) {
			t.Fatalf("转发文本缺少 %q：%s", want, out)
		}
	}
	if n := len([]rune(strings.SplitN(out, "\n", 3)[1])); n != 200 {
		t.Fatalf("过长文本应被截到 200 rune，得到 %d", n)
	}
}
