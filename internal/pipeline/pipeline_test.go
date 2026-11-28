package pipeline

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/watsonagenda/groupsentinel/internal/config"
	"github.com/watsonagenda/groupsentinel/internal/llm"
	"github.com/watsonagenda/groupsentinel/internal/model"
	"github.com/watsonagenda/groupsentinel/internal/rules"
	"github.com/watsonagenda/groupsentinel/internal/sink"
	"github.com/watsonagenda/groupsentinel/internal/store"
)

type stubClassifier struct {
	imp func(text string) int
	// hook 在每次 Classify 时把收到的 few-shot 样本抛出来，供测试断言
	hook func([]llm.Example)
}

func (s stubClassifier) Classify(_ context.Context, _ string, examples []llm.Example, msgs []model.Message) ([]llm.Verdict, error) {
	if s.hook != nil {
		s.hook(examples)
	}
	out := make([]llm.Verdict, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, llm.Verdict{Importance: s.imp(m.Text), Category: "stub", Reason: "stub", By: "llm"})
	}
	return out, nil
}

func newPipelineWith(t *testing.T, clf llm.Classifier) *Pipeline {
	t.Helper()
	cfg := &config.Config{
		LLM:     config.LLM{Batch: config.Batch{MaxSize: 3, MaxWaitSeconds: 30}, MaxExamples: 8},
		Storage: config.Storage{Path: t.TempDir()},
	}
	st, err := store.Open(cfg.Storage.Path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	engine, err := rules.New([]string{"g1"}, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return New(cfg, st, engine, clf, &sink.Sink{GroupID: "sink", DryRun: true})
}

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

func newTestPipeline(t *testing.T) (*Pipeline, *fakeSender, stubClassifier) {
	t.Helper()
	cfg := &config.Config{
		LLM: config.LLM{
			Provider:       "openai_compatible",
			Batch:          config.Batch{MaxSize: 10, MaxWaitSeconds: 0},
			MaxExamples:    8,
			InterestProfile: "测试画像",
		},
		Storage: config.Storage{Path: t.TempDir()},
	}
	st, err := store.Open(cfg.Storage.Path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	engine, err := rules.New([]string{"g1"}, []string{"限地区"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	fs := &fakeSender{}
	sk := &sink.Sink{GroupID: "sink", DryRun: false, MaxPerHour: 20, DailyCap: 200, Sender: fs}
	clf := stubClassifier{imp: func(text string) int {
		if strings.Contains(text, "漏洞") {
			return 3
		}
		return 2
	}}
	return New(cfg, st, engine, clf, sk), fs, clf
}

func TestPipelineFlow(t *testing.T) {
	pl, fs, _ := newTestPipeline(t)
	msgs := []model.Message{
		{Source: "qq", GroupID: "g1", SenderID: "u1", SenderName: "群主", Text: "限地区专享活动", TS: 1},
		{Source: "qq", GroupID: "g1", SenderID: "u1", SenderName: "群主", Text: "京东漏洞价 0 元购", TS: 2},
		{Source: "qq", GroupID: "g1", SenderID: "u2", SenderName: "路人", Text: "今天天气不错", TS: 3},
	}
	for _, m := range msgs {
		if dropped, err := pl.Ingest(m); err != nil || (m.Text == "限地区专享活动") != dropped {
			t.Fatalf("ingest %q: dropped=%v err=%v", m.Text, dropped, err)
		}
	}
	if err := pl.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fs.sent) != 1 || !strings.Contains(fs.sent[0], "sink|") {
		t.Fatalf("重要消息应转发到 sink 群：%v", fs.sent)
	}
	counts, err := pl.Store.Counts(0)
	if err != nil {
		t.Fatal(err)
	}
	if counts["total"] != 3 || counts["immediate"] != 1 || counts["digest"] != 1 || counts["ignored"] != 1 {
		t.Fatalf("分级统计不对：%+v", counts)
	}
}

func TestMaybeFlushTriggersOnSizeAndWait(t *testing.T) {
	calls := 0
	clf := stubClassifier{imp: func(string) int { return 2 }, hook: func([]llm.Example) { calls++ }}
	pl := newPipelineWith(t, clf)

	ingest := func(text string) {
		t.Helper()
		if _, err := pl.Ingest(model.Message{Source: "qq", GroupID: "g1", Text: text, TS: 1}); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()

	ingest("a")
	ingest("b")
	if err := pl.MaybeFlush(ctx); err != nil || calls != 0 {
		t.Fatalf("没到量不应触发：calls=%d err=%v", calls, err)
	}
	ingest("c")
	if err := pl.MaybeFlush(ctx); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("到量应触发一次，得到 %d", calls)
	}

	// max_wait_seconds=30 时不该触发；改成 0 后等待超时分支应触发
	ingest("d")
	if err := pl.MaybeFlush(ctx); err != nil || calls != 1 {
		t.Fatalf("30 秒窗口内不应触发：calls=%d", calls)
	}
	pl.Cfg.LLM.Batch.MaxWaitSeconds = 0
	if err := pl.MaybeFlush(ctx); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("等待超时应触发，得到 %d", calls)
	}
}

func TestLabeledExamplesEnterClassifier(t *testing.T) {
	var captured []llm.Example
	clf := stubClassifier{imp: func(string) int { return 2 },
		hook: func(ex []llm.Example) { captured = ex }}
	pl := newPipelineWith(t, clf)
	if _, err := pl.Ingest(model.Message{Source: "qq", GroupID: "g1", Text: "晚上八点维护", TS: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := pl.Ingest(model.Message{Source: "qq", GroupID: "g1", Text: "广告一条", TS: 2}); err != nil {
		t.Fatal(err)
	}
	if reply := pl.HandleCommand("重要 1"); !strings.Contains(reply, "已记录") {
		t.Fatalf("标注失败：%s", reply)
	}
	if err := pl.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(captured) != 1 || captured[0].Label != "重要" || !strings.Contains(captured[0].Text, "维护") {
		t.Fatalf("纠正样本应进入分类器：%+v", captured)
	}
}

func TestPipelineCommands(t *testing.T) {
	pl, _, _ := newTestPipeline(t)
	if _, err := pl.Ingest(model.Message{Source: "qq", GroupID: "g1", SenderID: "u1", Text: "拉人头助力", TS: 1}); err != nil {
		t.Fatal(err)
	}
	reply := pl.HandleCommand("规则 丢弃 拉人头")
	if !strings.Contains(reply, "已丢弃规则") {
		t.Fatalf("添加规则回复不对：%s", reply)
	}
	if dropped, _ := pl.Ingest(model.Message{Source: "qq", GroupID: "g1", SenderID: "u1", Text: "拉人头 again", TS: 2}); !dropped {
		t.Fatal("动态规则应立即生效")
	}
	if reply := pl.HandleCommand("重要 1"); !strings.Contains(reply, "已记录") {
		t.Fatalf("标注回复不对：%s", reply)
	}
	labels, err := pl.Store.Labels()
	if err != nil || len(labels) != 1 {
		t.Fatalf("标注未落库：%v %+v", err, labels)
	}
	if reply := pl.HandleCommand("状态"); !strings.Contains(reply, "最近24小时") {
		t.Fatalf("状态回复不对：%s", reply)
	}
}

func TestRuleCommandWithSpaces(t *testing.T) {
	pl, _, _ := newTestPipeline(t)
	reply := pl.HandleCommand("规则 丢弃 拉人头 一起砍")
	if !strings.Contains(reply, "拉人头 一起砍") {
		t.Fatalf("带空格的正则应原样保留：%s", reply)
	}
	if dropped, _ := pl.Ingest(model.Message{
		Source: "qq", GroupID: "g1", Text: "兄弟们拉人头 一起砍啊", TS: 9,
	}); !dropped {
		t.Fatal("带空格的正则应立即生效")
	}
	// 非法正则不应崩溃
	if reply := pl.HandleCommand("规则 丢弃 ("); !strings.Contains(reply, "无效") {
		t.Fatalf("非法正则应给出提示：%s", reply)
	}
	// 缺少类型
	if reply := pl.HandleCommand("规则 广告"); !strings.Contains(reply, "用法") {
		t.Fatalf("缺类型应给出用法：%s", reply)
	}
}

func TestPipelineFlushFailureDegrades(t *testing.T) {
	cfg := &config.Config{
		LLM:     config.LLM{Batch: config.Batch{MaxSize: 1, MaxWaitSeconds: 0}},
		Storage: config.Storage{Path: t.TempDir()},
	}
	st, err := store.Open(cfg.Storage.Path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	engine, err := rules.New([]string{"g1"}, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	pl := New(cfg, st, engine, errClassifier{}, &sink.Sink{})
	if _, err := pl.Ingest(model.Message{Source: "qq", GroupID: "g1", Text: "whatever", TS: 1}); err != nil {
		t.Fatal(err)
	}
	if err := pl.Flush(context.Background()); err == nil {
		t.Fatal("模型错误应当向上返回")
	}
	counts, err := st.Counts(0)
	if err != nil {
		t.Fatal(err)
	}
	if counts["digest"] != 1 {
		t.Fatalf("失败批次应降级进日报：%+v", counts)
	}
}

type errClassifier struct{}

func (errClassifier) Classify(_ context.Context, _ string, _ []llm.Example, _ []model.Message) ([]llm.Verdict, error) {
	return nil, context.DeadlineExceeded
}
