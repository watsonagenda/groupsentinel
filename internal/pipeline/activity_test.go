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
	"github.com/watsonagenda/groupsentinel/internal/verify"
)

// fixedClassifier 对每条消息返回同一判定。
type fixedClassifier struct{ v llm.Verdict }

func (f fixedClassifier) Classify(_ context.Context, _ string, _ []llm.Example, msgs []model.Message) ([]llm.Verdict, error) {
	out := make([]llm.Verdict, 0, len(msgs))
	for range msgs {
		out = append(out, f.v)
	}
	return out, nil
}

// ctxClassifier 记录每次判定收到的上下文，用于断言跨批聚类。
type ctxClassifier struct {
	mu      sync.Mutex
	verdict llm.Verdict
	prevs   []map[int64][]model.Message
}

func (c *ctxClassifier) Classify(ctx context.Context, profile string, examples []llm.Example, msgs []model.Message) ([]llm.Verdict, error) {
	return c.ClassifyWithContext(ctx, profile, examples, msgs, nil)
}

func (c *ctxClassifier) ClassifyWithContext(_ context.Context, _ string, _ []llm.Example,
	msgs []model.Message, prev map[int64][]model.Message) ([]llm.Verdict, error) {
	c.mu.Lock()
	c.prevs = append(c.prevs, prev)
	c.mu.Unlock()
	out := make([]llm.Verdict, 0, len(msgs))
	for range msgs {
		out = append(out, c.verdict)
	}
	return out, nil
}

type fakeVerifier struct{ res verify.Result }

func (f fakeVerifier) Verify(_ context.Context, _ model.Message, _ llm.Verdict) verify.Result {
	return f.res
}

func boolPtr(v bool) *bool { return &v }

func newActivityPipeline(t *testing.T, clf llm.Classifier) (*Pipeline, *fakeSender) {
	t.Helper()
	cfg := &config.Config{
		LLM:     config.LLM{Batch: config.Batch{MaxSize: 10, MaxWaitSeconds: 30}, MaxExamples: 8},
		Storage: config.Storage{Path: t.TempDir()},
		Cluster: config.Cluster{WindowSeconds: 600},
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
	sk := &sink.Sink{GroupID: "sink", DryRun: false, MaxPerHour: 20, DailyCap: 200, Sender: fs}
	return New(cfg, st, engine, clf, sk), fs
}

func ingestOne(t *testing.T, pl *Pipeline, group, sender, text string, ts int64) {
	t.Helper()
	if dropped, err := pl.Ingest(model.Message{
		Source: "qq", GroupID: group, SenderID: sender, SenderName: sender, Text: text, TS: ts,
	}); err != nil || dropped {
		t.Fatalf("ingest %q: dropped=%v err=%v", text, dropped, err)
	}
}

func onlyVerdict(t *testing.T, pl *Pipeline) store.Verdict {
	t.Helper()
	vs := pl.Store.VerdictSnapshot()
	if len(vs) != 1 {
		t.Fatalf("应有 1 条判定，得到 %d", len(vs))
	}
	for _, v := range vs {
		return v
	}
	return store.Verdict{}
}

func TestActivityPromoteSimple(t *testing.T) {
	clf := fixedClassifier{v: llm.Verdict{Importance: 2, Category: "活动", Reason: "搜关键词参与",
		By: "llm", ActivityKind: "keyword_search", Effort: "low"}}
	pl, fs := newActivityPipeline(t, clf)
	ingestOne(t, pl, "g1", "u1", "淘宝搜小宝盒参与活动", 1000)
	if err := pl.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fs.sent) != 1 {
		t.Fatalf("简单关键词活动应升级为立即转发：%v", fs.sent)
	}
	if v := onlyVerdict(t, pl); v.Importance != 3 || v.ActivityKind != "keyword_search" {
		t.Fatalf("判定应升级为 3 并保留活动类型：%+v", v)
	}
}

func TestActivityDowngradesComplexAndCheckin(t *testing.T) {
	cases := []struct {
		name string
		v    llm.Verdict
	}{
		{"复杂要花钱", llm.Verdict{Importance: 3, ActivityKind: "complex_spend", Effort: "high", By: "llm"}},
		{"日常签到", llm.Verdict{Importance: 3, ActivityKind: "checkin", Effort: "low", By: "llm"}},
		{"高成本", llm.Verdict{Importance: 3, ActivityKind: "other", Effort: "high", By: "llm"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pl, fs := newActivityPipeline(t, fixedClassifier{v: c.v})
			ingestOne(t, pl, "g1", "u1", "某活动", 1000)
			if err := pl.Flush(context.Background()); err != nil {
				t.Fatal(err)
			}
			if len(fs.sent) != 0 {
				t.Fatalf("复杂/签到活动不应自动转发：%v", fs.sent)
			}
			if v := onlyVerdict(t, pl); v.Importance != 2 {
				t.Fatalf("复杂/签到活动应降级为 2：%+v", v)
			}
		})
	}
}

func TestFragmentNotForwarded(t *testing.T) {
	// 碎片即使被标成简单活动也不单独转发，防止同一活动发几条就转发几次。
	clf := fixedClassifier{v: llm.Verdict{Importance: 3, Category: "补充", By: "llm",
		ActivityKind: "keyword_search", Effort: "low", Fragment: true}}
	pl, fs := newActivityPipeline(t, clf)
	ingestOne(t, pl, "g1", "u1", "水多水多", 1000)
	if err := pl.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fs.sent) != 0 {
		t.Fatalf("活动碎片不应单独转发：%v", fs.sent)
	}
	v := onlyVerdict(t, pl)
	if v.Importance != 2 || !v.Fragment {
		t.Fatalf("碎片应降为 2 并保留标记：%+v", v)
	}
}

func TestActivityPolicyDisabled(t *testing.T) {
	pl, fs := newActivityPipeline(t, fixedClassifier{v: llm.Verdict{Importance: 2, By: "llm",
		ActivityKind: "keyword_search", Effort: "low"}})
	pl.Cfg.Activity.Enabled = boolPtr(false)
	ingestOne(t, pl, "g1", "u1", "淘宝搜小宝盒", 1000)
	if err := pl.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fs.sent) != 0 {
		t.Fatalf("关闭活动策略后不应升级转发：%v", fs.sent)
	}
}

func TestUncertainSimpleActivityStillNotForwarded(t *testing.T) {
	// 红线优先：拿不准的简单活动也不自动转发。
	pl, fs := newActivityPipeline(t, fixedClassifier{v: llm.Verdict{Importance: 2, By: "llm",
		ActivityKind: "direct_claim", Effort: "low", Uncertain: true}})
	ingestOne(t, pl, "g1", "u1", "点开就能领", 1000)
	if err := pl.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fs.sent) != 0 {
		t.Fatalf("拿不准的消息绝不能自动转发：%v", fs.sent)
	}
}

func TestVerifySuspectDowngrades(t *testing.T) {
	pl, fs := newActivityPipeline(t, fixedClassifier{v: llm.Verdict{Importance: 3, By: "llm", ActivityKind: "other", Effort: "low"}})
	pl.SetVerifier(fakeVerifier{res: verify.Result{Status: "suspect", Note: "疑似诱导充值"}})
	ingestOne(t, pl, "g1", "u1", "先交钱后返利", 1000)
	if err := pl.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fs.sent) != 0 {
		t.Fatalf("核实存疑的消息不应转发：%v", fs.sent)
	}
	v := onlyVerdict(t, pl)
	if v.Importance != 2 || v.VerifyStatus != "suspect" || !strings.Contains(v.VerifyNote, "充值") {
		t.Fatalf("核实存疑应降级并落库：%+v", v)
	}
}

func TestVerifyFailOpenForwards(t *testing.T) {
	pl, fs := newActivityPipeline(t, fixedClassifier{v: llm.Verdict{Importance: 3, By: "llm", ActivityKind: "other", Effort: "low"}})
	pl.SetVerifier(fakeVerifier{res: verify.Result{Status: "error", Note: "搜索失败，本条未核实"}})
	ingestOne(t, pl, "g1", "u1", "漏洞价 0 元购", 1000)
	if err := pl.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fs.sent) != 1 {
		t.Fatalf("核实失败必须 fail-open 照常转发：%v", fs.sent)
	}
	if strings.Contains(fs.sent[0], "核实：") {
		t.Fatalf("失败状态不应附进转发文本：%s", fs.sent[0])
	}
	if v := onlyVerdict(t, pl); v.VerifyStatus != "error" {
		t.Fatalf("失败状态应落库：%+v", v)
	}
}

func TestVerifyOKNoteAppended(t *testing.T) {
	pl, fs := newActivityPipeline(t, fixedClassifier{v: llm.Verdict{Importance: 3, By: "llm", ActivityKind: "other", Effort: "low"}})
	pl.SetVerifier(fakeVerifier{res: verify.Result{Status: "ok", Note: "官方活动页佐证"}})
	ingestOne(t, pl, "g1", "u1", "预约领周边", 1000)
	if err := pl.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fs.sent) != 1 || !strings.Contains(fs.sent[0], "核实：官方活动页佐证") {
		t.Fatalf("核实结论应附进转发文本：%v", fs.sent)
	}
	if v := onlyVerdict(t, pl); v.VerifyStatus != "ok" || v.VerifyNote == "" {
		t.Fatalf("核实结论应落库：%+v", v)
	}
}

func TestClusterContextInjectedAcrossBatches(t *testing.T) {
	clf := &ctxClassifier{verdict: llm.Verdict{Importance: 2, By: "llm", ActivityKind: "other", Effort: "medium"}}
	pl, _ := newActivityPipeline(t, clf)
	ingestOne(t, pl, "g1", "u1", "小宝盒活动来了", 1000)
	if err := pl.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	ingestOne(t, pl, "g1", "u1", "水多水多", 1060)
	seq2 := pl.Store.LastSeq()
	if err := pl.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(clf.prevs) != 2 {
		t.Fatalf("应有两次判定，得到 %d", len(clf.prevs))
	}
	ctxMsgs := clf.prevs[1][seq2]
	if len(ctxMsgs) != 1 || !strings.Contains(ctxMsgs[0].Text, "小宝盒") {
		t.Fatalf("第二批应看到同一发送者的上文：%+v", clf.prevs[1])
	}
	// 时间窗外的旧消息不应再作为上下文。
	ingestOne(t, pl, "g1", "u1", "三天后另一条", 1060+3600)
	seq3 := pl.Store.LastSeq()
	if err := pl.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if msgs := clf.prevs[2][seq3]; len(msgs) != 0 {
		t.Fatalf("时间窗外的消息不应作为上文：%+v", msgs)
	}
}

func TestClusterDisabledNoContext(t *testing.T) {
	clf := &ctxClassifier{verdict: llm.Verdict{Importance: 2, By: "llm", ActivityKind: "other", Effort: "medium"}}
	pl, _ := newActivityPipeline(t, clf)
	pl.Cfg.Cluster.Enabled = boolPtr(false)
	ingestOne(t, pl, "g1", "u1", "活动一", 1000)
	_ = pl.Flush(context.Background())
	ingestOne(t, pl, "g1", "u1", "水多", 1060)
	seq2 := pl.Store.LastSeq()
	_ = pl.Flush(context.Background())
	if len(clf.prevs[1][seq2]) != 0 {
		t.Fatalf("关闭聚类后不应注入上文：%+v", clf.prevs[1])
	}
}

func TestVerifyNotCalledForDigest(t *testing.T) {
	pl, fs := newActivityPipeline(t, fixedClassifier{v: llm.Verdict{Importance: 2, By: "llm", ActivityKind: "other", Effort: "low"}})
	fv := &countingVerifier{}
	pl.SetVerifier(fv)
	ingestOne(t, pl, "g1", "u1", "普通消息", 1000)
	if err := pl.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if fv.calls != 0 || len(fs.sent) != 0 {
		t.Fatalf("只核实即将转发的消息：calls=%d sent=%v", fv.calls, fs.sent)
	}
}

type countingVerifier struct{ calls int }

func (c *countingVerifier) Verify(_ context.Context, _ model.Message, _ llm.Verdict) verify.Result {
	c.calls++
	return verify.Result{Status: "ok"}
}
