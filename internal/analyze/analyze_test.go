package analyze

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/watsonagenda/groupsentinel/internal/config"
	"github.com/watsonagenda/groupsentinel/internal/llm"
	"github.com/watsonagenda/groupsentinel/internal/store"
)

type fakeAnalyzer struct {
	out      llm.AnalysisOutput
	err      error
	draft    llm.DraftOutput
	draftErr error
	lastIn   llm.AnalysisInput
}

func (f *fakeAnalyzer) Analyze(_ context.Context, in llm.AnalysisInput) (llm.AnalysisOutput, error) {
	f.lastIn = in
	return f.out, f.err
}

func (f *fakeAnalyzer) DraftRules(context.Context, llm.DraftRequest) (llm.DraftOutput, error) {
	return f.draft, f.draftErr
}

func testConfig() *config.Config {
	return &config.Config{
		Rules: config.Rules{GroupAllowlist: []string{"1"}}, // seed 的消息都在群 "1"
		LLM:   config.LLM{Model: "test-model", AnalyzeMaxCards: 200},
		Train: config.Train{MinConfirmed: 3, TargetCount: 100, TargetHours: 24, MaxCount: 1000},
	}
}

func newTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("打开 store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// seed 追加一条消息并给一条人工标签；重要性 0 表示不打标签。
func seed(t *testing.T, st *store.Store, text string, importance int, by, note string) int64 {
	t.Helper()
	seq, err := st.AppendMessage(&store.Record{
		Source: "test", GroupID: "1", GroupName: "测试群", SenderID: "2", SenderName: "某人",
		Text: text, TS: time.Now().UnixNano(),
	})
	if err != nil {
		t.Fatalf("追加消息 %q: %v", text, err)
	}
	if importance > 0 {
		l := store.LabelRecord{Seq: seq, Importance: importance, Note: note, By: by}
		if by == "" {
			l.By = "webui"
		}
		if err := st.AppendReview(l); err != nil {
			t.Fatalf("写标签: %v", err)
		}
	}
	return seq
}

func TestSamplesFilters(t *testing.T) {
	st := newTestStore(t)
	seed(t, st, "重要消息", 3, "webui", "")
	seed(t, st, "垃圾广告", 1, "webui", "")
	seed(t, st, "批量确认的", 2, "webui-bulk", "")
	seed(t, st, "用户也拿不准", 2, "", "")
	// 把"拿不准"改成 defer 车道
	seqDefer := int64(4)
	if err := st.AppendReview(store.LabelRecord{Seq: seqDefer, Lane: "defer", By: "webui"}); err != nil {
		t.Fatalf("写 defer 标签: %v", err)
	}
	seed(t, st, "没有标签的", 0, "", "")

	svc := New(st, &fakeAnalyzer{}, testConfig())
	got := svc.Samples("", 0)
	if len(got) != 2 {
		t.Fatalf("应只剩 2 条有效样本，得到 %d", len(got))
	}
	seen := map[string]bool{}
	for _, sm := range got {
		seen[sm.Record.Text] = true
	}
	if !seen["重要消息"] || !seen["垃圾广告"] {
		t.Fatalf("样本内容不对：%+v", seen)
	}
}

func TestSamplesSessionFilter(t *testing.T) {
	st := newTestStore(t)
	if _, err := st.AppendMessage(&store.Record{
		Source: "test", GroupID: "1", Text: "会话内", TrainSession: "tr_1", TS: 1,
	}); err != nil {
		t.Fatalf("追加消息: %v", err)
	}
	if err := st.AppendReview(store.LabelRecord{Seq: 1, Importance: 3, By: "webui"}); err != nil {
		t.Fatalf("写标签: %v", err)
	}
	seed(t, st, "会话外", 3, "webui", "")

	svc := New(st, &fakeAnalyzer{}, testConfig())
	if got := svc.Samples("tr_1", 0); len(got) != 1 || got[0].Record.Text != "会话内" {
		t.Fatalf("会话过滤不对：%+v", got)
	}
	if got := svc.Samples("tr_other", 0); len(got) != 0 {
		t.Fatalf("其它会话应为空，得到 %d", len(got))
	}
}

func TestPickBalanced(t *testing.T) {
	var in []Sample
	for imp := 1; imp <= 3; imp++ {
		for i := 0; i < 4; i++ {
			in = append(in, Sample{
				Record: store.Record{Seq: int64(imp*100 + i), Text: fmt.Sprintf("i%d-%d", imp, i)},
				Label:  store.LabelRecord{Importance: imp},
			})
		}
	}
	// 一条带备注，应优先保留
	in[0].Label.Note = "这条要留着"
	out := pickBalanced(in, 6)
	if len(out) != 6 {
		t.Fatalf("应取 6 条，得到 %d", len(out))
	}
	if out[0].Label.Note == "" {
		t.Fatalf("带备注的样本应被优先保留")
	}
	counts := map[int]int{}
	for _, sm := range out {
		counts[sm.Label.Importance]++
	}
	if counts[1] != 2 || counts[2] != 2 || counts[3] != 2 {
		t.Fatalf("应 3/2/1 分层各 2 条：%+v", counts)
	}
	for i := 1; i < len(out); i++ {
		if out[i].Record.Seq < out[i-1].Record.Seq {
			t.Fatalf("结果应按 seq 升序")
		}
	}
}

func TestStartInsufficient(t *testing.T) {
	st := newTestStore(t)
	seed(t, st, "一", 3, "webui", "")
	seed(t, st, "二", 1, "webui", "")
	svc := New(st, &fakeAnalyzer{}, testConfig())
	if _, err := svc.StartAnalyze(""); !errors.Is(err, ErrInsufficient) {
		t.Fatalf("样本不足应报 ErrInsufficient，得到 %v", err)
	}
}

func waitJob(t *testing.T, svc *Service, timeout time.Duration) Job {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if j, ok := svc.Job(); ok && j.Status != "running" {
			return j
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("等待分析任务超时")
	return Job{}
}

func TestAnalyzeLifecycleAndAccept(t *testing.T) {
	st := newTestStore(t)
	seed(t, st, "限时秒杀", 3, "webui", "这种必须立刻发")
	seed(t, st, "淘宝客广告", 1, "webui", "")
	seed(t, st, "截止提醒", 3, "webui", "")
	seed(t, st, "闲聊", 1, "webui", "")

	an := &fakeAnalyzer{out: llm.AnalysisOutput{
		Profile: "只关心截止与限时优惠",
		Rules: []llm.RuleDraft{
			{Kind: "drop", Title: "广告", Pattern: "广告"},
			{Kind: "hint", Title: "截止", Description: "截止日期要立刻转发"},
		},
		FewShots: []store.ExampleRecord{{Text: "截止提醒", Label: "重要"}},
	}}
	svc := New(st, an, testConfig())
	job, err := svc.StartAnalyze("")
	if err != nil {
		t.Fatalf("StartAnalyze: %v", err)
	}
	final := waitJob(t, svc, 2*time.Second)
	if final.Status != "done" {
		t.Fatalf("任务应完成：%+v", final)
	}
	if an.lastIn.MaxRules <= 0 || len(an.lastIn.Cards) != 4 {
		t.Fatalf("分析输入不对：cards=%d", len(an.lastIn.Cards))
	}

	rec, ok, err := st.LatestAnalysis()
	if err != nil || !ok {
		t.Fatalf("应有分析记录：ok=%v err=%v", ok, err)
	}
	if rec.ID != job.ID || rec.Profile == "" || len(rec.Rules) != 2 {
		t.Fatalf("分析记录不对：%+v", rec)
	}
	for _, r := range rec.Rules {
		if !r.Disabled {
			t.Fatalf("草稿规则必须默认停用")
		}
	}

	res, err := svc.Accept(job.ID, true, []int{0}, true)
	if err != nil {
		t.Fatalf("Accept: %v", err)
	}
	if !res.ProfileSaved || len(res.RulesCreated) != 1 {
		t.Fatalf("采纳结果不对：%+v", res)
	}
	if p, ok, _ := st.LoadProfile(); !ok || p != "只关心截止与限时优惠" {
		t.Fatalf("画像未写入：%q", p)
	}
	var found bool
	for _, r := range st.RulesCurrent() {
		if r.Pattern == "广告" && !r.Disabled && r.Source == "analysis" {
			found = true
		}
	}
	if !found {
		t.Fatalf("启用的规则未出现在当前规则集")
	}
	rec2, _, _ := st.AnalysisByID(job.ID)
	if !rec2.Accepted {
		t.Fatalf("分析记录应标记已采纳")
	}
	if _, err := svc.Accept(job.ID, false, nil, false); !errors.Is(err, ErrAccepted) {
		t.Fatalf("重复采纳应报 ErrAccepted，得到 %v", err)
	}
}

func TestAcceptSkipsInvalidRegex(t *testing.T) {
	st := newTestStore(t)
	if err := st.AppendAnalysis(store.AnalysisRecord{
		ID:      "an_bad",
		Profile: "p",
		Rules:   []store.RuleRecord{{Kind: "drop", Pattern: "(", Title: "坏正则"}},
	}); err != nil {
		t.Fatalf("写分析记录: %v", err)
	}
	svc := New(st, &fakeAnalyzer{}, testConfig())
	res, err := svc.Accept("an_bad", false, []int{0}, true)
	if err != nil {
		t.Fatalf("Accept: %v", err)
	}
	if len(res.RulesCreated) != 0 {
		t.Fatalf("无效正则应被跳过：%+v", res)
	}
	if _, err := svc.Accept("an_missing", false, nil, false); !errors.Is(err, ErrNotFound) {
		t.Fatalf("不存在应报 ErrNotFound，得到 %v", err)
	}
}

func TestAnalyzeFailureSetsJobError(t *testing.T) {
	st := newTestStore(t)
	seed(t, st, "一", 3, "webui", "")
	seed(t, st, "二", 2, "webui", "")
	seed(t, st, "三", 1, "webui", "")
	an := &fakeAnalyzer{err: errors.New("模型超时")}
	svc := New(st, an, testConfig())
	if _, err := svc.StartAnalyze(""); err != nil {
		t.Fatalf("StartAnalyze: %v", err)
	}
	final := waitJob(t, svc, 2*time.Second)
	if final.Status != "failed" || final.Error == "" {
		t.Fatalf("失败任务应带错误：%+v", final)
	}
}

func TestReplayMetrics(t *testing.T) {
	st := newTestStore(t)
	seed(t, st, "限时广告A", 1, "webui", "")
	seed(t, st, "限时广告B", 1, "webui", "")
	seed(t, st, "普通闲聊", 1, "webui", "")
	seed(t, st, "干货福利", 3, "webui", "")

	svc := New(st, &fakeAnalyzer{}, testConfig())

	res := svc.Replay(nil, []llm.RuleDraft{{Kind: "drop", Title: "广告", Pattern: "广告"}}, 0)
	if len(res) != 1 {
		t.Fatalf("应回放 1 条草稿，得到 %d", len(res))
	}
	drop := res[0]
	if !drop.Replayable || drop.Hits != 2 || drop.HitNegative != 2 || drop.HitPositive != 0 {
		t.Fatalf("drop 命中不对：%+v", drop)
	}
	if drop.Precision != 1 || drop.Coverage != 2.0/3.0 {
		t.Fatalf("drop 指标不对：p=%f c=%f", drop.Precision, drop.Coverage)
	}

	res = svc.Replay(nil, []llm.RuleDraft{{Kind: "keep", Title: "干货", Pattern: "干货"}}, 0)
	keep := res[0]
	if keep.Hits != 1 || keep.HitPositive != 1 || keep.Precision != 1 || keep.Coverage != 1 {
		t.Fatalf("keep 指标不对：%+v", keep)
	}

	res = svc.Replay(nil, []llm.RuleDraft{
		{Kind: "hint", Title: "提示", Description: "自然语言"},
		{Kind: "drop", Title: "坏", Pattern: "("},
	}, 0)
	if len(res) != 2 || res[0].Replayable || res[1].Replayable {
		t.Fatalf("hint/坏正则应不可回放：%+v", res)
	}
	if len(res[0].Warnings) == 0 || len(res[1].Warnings) == 0 {
		t.Fatalf("不可回放应带说明")
	}

	// drop 规则命中重要消息 → 误伤警告
	res = svc.Replay(nil, []llm.RuleDraft{{Kind: "drop", Title: "误伤", Pattern: "干货"}}, 0)
	if len(res[0].Warnings) == 0 || res[0].HitPositive != 1 {
		t.Fatalf("应提示误伤：%+v", res[0])
	}

	// 规则库 ID 路径
	if err := st.AppendRuleRecord(store.RuleRecord{Kind: "drop", Pattern: "广告", Title: "旧规则"}); err != nil {
		t.Fatalf("写规则: %v", err)
	}
	var ruleID string
	for _, r := range st.RulesCurrent() {
		if r.Title == "旧规则" {
			ruleID = r.ID
		}
	}
	if ruleID == "" {
		t.Fatalf("规则 ID 未生成")
	}
	res = svc.Replay([]string{ruleID}, nil, 0)
	if len(res) != 1 || res[0].Source != "rule:"+ruleID || res[0].Hits != 2 {
		t.Fatalf("规则回放不对：%+v", res)
	}
}
