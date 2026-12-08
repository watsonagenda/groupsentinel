package pipeline

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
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

func TestIngestDedupAndAllowlist(t *testing.T) {
	pl, _, _ := newTestPipeline(t)
	msg := model.Message{Source: "qq", GroupID: "g1", SenderID: "u1", Text: "同一条", TS: 1}
	if dropped, _ := pl.Ingest(msg); dropped {
		t.Fatal("首条不应被丢弃")
	}
	if dropped, _ := pl.Ingest(msg); !dropped {
		// 去重走的是入库层：第二次 uid 相同，Ingest 返回 dup
		t.Fatal("重复消息应被识别")
	}
	counts, _ := pl.Store.Counts(0)
	if counts["total"] != 1 {
		t.Fatalf("重复消息不应二次入库：%+v", counts)
	}

	// 白名单外的群直接丢弃
	outside := model.Message{Source: "qq", GroupID: "g2", SenderID: "u1", Text: "别的群", TS: 2}
	dropped, err := pl.Ingest(outside)
	if err != nil || !dropped {
		t.Fatalf("白名单外的群应被丢弃：dropped=%v err=%v", dropped, err)
	}
}

func TestDigestCapsAtTwenty(t *testing.T) {
	cfg := &config.Config{
		LLM:     config.LLM{Batch: config.Batch{MaxSize: 100, MaxWaitSeconds: 0}, MaxExamples: 8},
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
	pl := New(cfg, st, engine, stubClassifier{imp: func(string) int { return 2 }}, &sink.Sink{})
	now := time.Now().Unix()
	for i := 0; i < 25; i++ {
		if _, err := pl.Ingest(model.Message{Source: "qq", GroupID: "g1", Text: fmt.Sprintf("消息%d", i), TS: now + int64(i)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := pl.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	digest := pl.DigestText(24)
	if n := strings.Count(digest, "- ["); n != 20 {
		t.Fatalf("日报最多 20 条，得到 %d", n)
	}
	if !strings.Contains(digest, "消息24") {
		t.Fatal("日报应保留最新的消息")
	}
}

func TestStatusExtraStatus(t *testing.T) {
	pl, _, _ := newTestPipeline(t)
	pl.ExtraStatus = func() string { return "协议端队列满丢弃 3 条" }
	status := pl.HandleCommand("状态")
	if !strings.Contains(status, "协议端队列满丢弃 3 条") {
		t.Fatalf("附加状态未展示：%s", status)
	}
}

func TestDigestIncludesRateLimitedImportant(t *testing.T) {
	cfg := &config.Config{
		LLM:     config.LLM{Batch: config.Batch{MaxSize: 1, MaxWaitSeconds: 0}, MaxExamples: 8},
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
	fs := &fakeSender{}
	// MaxPerHour=0：全部重要消息都被限流挡下，一条也发不出去
	sk := &sink.Sink{GroupID: "g", DryRun: false, MaxPerHour: 0, DailyCap: 0, Sender: fs,
		Log: func(string, ...any) {}}
	pl := New(cfg, st, engine, stubClassifier{imp: func(string) int { return 3 }}, sk)
	now := time.Now().Unix()
	if _, err := pl.Ingest(model.Message{Source: "qq", GroupID: "g1", Text: "重要但被限流", TS: now}); err != nil {
		t.Fatal(err)
	}
	if err := pl.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fs.sent) != 0 {
		t.Fatalf("限额为 0 时不应发出任何消息：%v", fs.sent)
	}
	digest := pl.DigestText(24)
	if !strings.Contains(digest, "重要但被限流") {
		t.Fatalf("被限流的重要消息必须出现在日报里：\n%s", digest)
	}
}

func TestConcurrentIngestFlushLabel(t *testing.T) {
	// 并发灌入 + 判定 + 标注，race 检测器会抓数据竞争
	cfg := &config.Config{
		LLM:     config.LLM{Batch: config.Batch{MaxSize: 5, MaxWaitSeconds: 0}, MaxExamples: 8},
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
	pl := New(cfg, st, engine, stubClassifier{imp: func(string) int { return 2 }}, &sink.Sink{})

	var wg sync.WaitGroup
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				if _, err := pl.Ingest(model.Message{
					Source: "qq", GroupID: "g1", SenderID: fmt.Sprintf("u%d", w),
					Text: fmt.Sprintf("w%d-i%d", w, i), TS: int64(w*100 + i),
				}); err != nil {
					t.Error(err)
					return
				}
				if i%3 == 0 {
					_ = pl.HandleCommand(fmt.Sprintf("重要 %d", i+1))
				}
				if i%5 == 0 {
					_ = pl.MaybeFlush(context.Background())
				}
			}
		}(w)
	}
	wg.Wait()
	if err := pl.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	counts, err := pl.Store.Counts(0)
	if err != nil {
		t.Fatal(err)
	}
	if counts["total"] != 160 {
		t.Fatalf("应全部入库 160 条，得到 %d", counts["total"])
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

type uncertainClassifier struct{ uncertain bool }

func (u uncertainClassifier) Classify(_ context.Context, _ string, _ []llm.Example, msgs []model.Message) ([]llm.Verdict, error) {
	out := make([]llm.Verdict, 0, len(msgs))
	for range msgs {
		out = append(out, llm.Verdict{Importance: 3, Category: "模糊", Reason: "像广告又像福利", By: "llm", Uncertain: u.uncertain, Confidence: 0.4})
	}
	return out, nil
}

func TestUncertainNeverAutoForward(t *testing.T) {
	pl, fs, _ := newTestPipeline(t)
	pl.LLM = uncertainClassifier{uncertain: true}
	if _, err := pl.Ingest(model.Message{Source: "qq", GroupID: "g1", SenderID: "u1", Text: "说不清", TS: time.Now().Unix()}); err != nil {
		t.Fatal(err)
	}
	if err := pl.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fs.sent) != 0 {
		t.Fatalf("拿不准的消息绝不能自动转发：%v", fs.sent)
	}
	vs := pl.Store.VerdictSnapshot()
	var v store.Verdict
	for _, x := range vs {
		v = x
	}
	if v.Importance != 2 || !v.Uncertain {
		t.Fatalf("拿不准应封顶为 2 并标记 uncertain：%+v", v)
	}
	digest := pl.DigestText(24)
	if !strings.Contains(digest, "拿不准") {
		t.Fatalf("日报应单列拿不准区块：\n%s", digest)
	}
}

func TestTrainVerdictsNotForwarded(t *testing.T) {
	pl, fs, _ := newTestPipeline(t)
	pl.TrainSessionFor = func(model.Message) string { return "tr_test" }
	if _, err := pl.Ingest(model.Message{Source: "qq", GroupID: "g1", SenderID: "u1", Text: "漏洞价 训练样本", TS: time.Now().Unix()}); err != nil {
		t.Fatal(err)
	}
	if err := pl.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fs.sent) != 0 {
		t.Fatalf("训练期间的判定绝不能转发：%v", fs.sent)
	}
	vs := pl.Store.VerdictSnapshot()
	for _, v := range vs {
		if v.Mode != "train" {
			t.Fatalf("训练样本判定应带 mode=train：%+v", v)
		}
	}
	counts, _ := pl.Store.Counts(0)
	if counts["total"] != 0 {
		t.Fatalf("训练数据不应计入生产统计：%+v", counts)
	}
}

func TestWhitelistIsStorageGate(t *testing.T) {
	pl, _, _ := newTestPipeline(t)
	if dropped, err := pl.Ingest(model.Message{Source: "qq", GroupID: "g2", SenderID: "u9", Text: "群外消息", TS: 9}); err != nil || !dropped {
		t.Fatalf("白名单外消息应立即丢弃：%v", err)
	}
	counts, _ := pl.Store.Counts(0)
	if counts["total"] != 0 {
		t.Fatalf("白名单外消息不得入库：%+v", counts)
	}
	if _, _, err := pl.Store.ReadAll(); err != nil {
		t.Fatal(err)
	}
}
