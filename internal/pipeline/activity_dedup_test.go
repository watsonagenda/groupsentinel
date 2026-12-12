package pipeline

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/watsonagenda/groupsentinel/internal/config"
	"github.com/watsonagenda/groupsentinel/internal/llm"
	"github.com/watsonagenda/groupsentinel/internal/model"
	"github.com/watsonagenda/groupsentinel/internal/rules"
	"github.com/watsonagenda/groupsentinel/internal/sink"
	"github.com/watsonagenda/groupsentinel/internal/store"
)

func dedupMinutesPtr(v int) *int { return &v }

func newDedupPipeline(t *testing.T, minutes *int) (*Pipeline, *fakeSender) {
	t.Helper()
	cfg := &config.Config{
		LLM:     config.LLM{Batch: config.Batch{MaxSize: 10, MaxWaitSeconds: 30}, MaxExamples: 8},
		Storage: config.Storage{Path: t.TempDir()},
		Cluster: config.Cluster{WindowSeconds: 600},
		Activity: config.Activity{
			DedupMinutes: minutes,
		},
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
	sk := &sink.Sink{GroupID: "sink", DryRun: false, MaxPerHour: 20, DailyCap: 200, Sender: fs,
		Log: func(string, ...any) {}}
	clf := fixedClassifier{v: llm.Verdict{Importance: 3, Category: "活动", By: "llm",
		ActivityKind: "keyword_search", Effort: "low"}}
	return New(cfg, st, engine, clf, sk), fs
}

func ingestDedupMessage(t *testing.T, pl *Pipeline, text string, ts int64) int64 {
	t.Helper()
	if dropped, err := pl.Ingest(modelMessageForDedup(text, ts)); err != nil || dropped {
		t.Fatalf("ingest %q: dropped=%v err=%v", text, dropped, err)
	}
	return pl.Store.LastSeq()
}

func modelMessageForDedup(text string, ts int64) model.Message {
	return model.Message{Source: "qq", GroupID: "g1", SenderID: "u1", SenderName: "发送者", Text: text, TS: ts}
}

func verdictForSeq(t *testing.T, pl *Pipeline, seq int64) store.Verdict {
	t.Helper()
	v, ok := pl.Store.VerdictSnapshot()[seq]
	if !ok {
		t.Fatalf("seq %d 缺少判定", seq)
	}
	return v
}

func TestCrossBatchDuplicateActivityIsNotForwarded(t *testing.T) {
	pl, fs := newDedupPipeline(t, dedupMinutesPtr(360))
	seq1 := ingestDedupMessage(t, pl, "点这里领券 https://example.com/a?x=1", 1000)
	if err := pl.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	seq2 := ingestDedupMessage(t, pl, "同一场活动 https://example.com/a?x=1", 1060)
	if err := pl.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}

	if len(fs.sent) != 1 {
		t.Fatalf("同一活动只应转发一次：%v", fs.sent)
	}
	v := verdictForSeq(t, pl, seq2)
	if v.Importance != 2 || !strings.Contains(v.Reason, "重复") {
		t.Fatalf("重复活动应降级进日报：%+v", v)
	}
	if first := verdictForSeq(t, pl, seq1); first.Importance != 3 {
		t.Fatalf("首次活动不应被去重政策改写：%+v", first)
	}
}

func TestActivityDedupDisabledForwardsAgain(t *testing.T) {
	pl, fs := newDedupPipeline(t, dedupMinutesPtr(0))
	ingestDedupMessage(t, pl, "点这里领券 https://example.com/a", 1000)
	if err := pl.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	ingestDedupMessage(t, pl, "点这里领券 https://example.com/a", 1060)
	if err := pl.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fs.sent) != 2 {
		t.Fatalf("关闭去重后同一活动可再次转发：%v", fs.sent)
	}
}

func TestDryRunDoesNotOccupyDedupWindow(t *testing.T) {
	pl, fs := newDedupPipeline(t, dedupMinutesPtr(360))
	pl.Sink.DryRun = true
	ingestDedupMessage(t, pl, "点这里领券 https://example.com/dry-run", 1000)
	if err := pl.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	pl.Sink.DryRun = false
	ingestDedupMessage(t, pl, "点这里领券 https://example.com/dry-run", 1060)
	if err := pl.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fs.sent) != 1 {
		t.Fatalf("演练不应占用去重窗口：%v", fs.sent)
	}
}

func TestRateLimitedForwardDoesNotOccupyDedupWindow(t *testing.T) {
	pl, fs := newDedupPipeline(t, dedupMinutesPtr(360))
	pl.Sink.MaxPerHour = 0
	pl.Sink.DailyCap = 0
	ingestDedupMessage(t, pl, "点这里领券 https://example.com/rate-limit", 1000)
	if err := pl.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	pl.Sink.SetLimits(20, 200)
	ingestDedupMessage(t, pl, "点这里领券 https://example.com/rate-limit", 1060)
	if err := pl.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fs.sent) != 1 {
		t.Fatalf("限流未发出时不应占用去重窗口：%v", fs.sent)
	}
}

func TestActivityDedupUsesNormalizedTextWithoutURL(t *testing.T) {
	pl, fs := newDedupPipeline(t, dedupMinutesPtr(360))
	ingestDedupMessage(t, pl, "淘宝搜 小宝盒，立刻领券！", 1000)
	if err := pl.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	ingestDedupMessage(t, pl, "淘宝搜   小宝盒 立刻领券", 1060)
	if err := pl.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fs.sent) != 1 {
		t.Fatalf("无链接的重复文本也应去重：%v", fs.sent)
	}
}

func TestActivityDedupRecoversAfterRestart(t *testing.T) {
	dir := t.TempDir()
	var st *store.Store
	t.Cleanup(func() {
		if st != nil {
			_ = st.Close()
		}
	})
	open := func() *Pipeline {
		t.Helper()
		if st != nil {
			if err := st.Close(); err != nil {
				t.Fatal(err)
			}
		}
		var err error
		st, err = store.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		cfg := &config.Config{
			LLM:     config.LLM{Batch: config.Batch{MaxSize: 10, MaxWaitSeconds: 30}, MaxExamples: 8},
			Storage: config.Storage{Path: dir},
			Activity: config.Activity{
				DedupMinutes: dedupMinutesPtr(360),
			},
		}
		engine, err := rules.New([]string{"g1"}, nil, nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		fs := &fakeSender{}
		sk := &sink.Sink{GroupID: "sink", DryRun: false, MaxPerHour: 20, DailyCap: 200, Sender: fs}
		clf := fixedClassifier{v: llm.Verdict{Importance: 3, By: "llm",
			ActivityKind: "keyword_search", Effort: "low"}}
		return New(cfg, st, engine, clf, sk)
	}

	now := time.Now().Unix()
	var senders []*fakeSender
	var lastFS *fakeSender
	pl := open()
	lastFS = pl.Sink.Sender.(*fakeSender)
	senders = append(senders, lastFS)
	ingestDedupMessage(t, pl, "点这里领券 https://example.com/restart", now-60)
	if err := pl.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}

	pl = open()
	lastFS = pl.Sink.Sender.(*fakeSender)
	senders = append(senders, lastFS)
	ingestDedupMessage(t, pl, "点这里领券 https://example.com/restart", now)
	if err := pl.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, fs := range senders {
		total += len(fs.sent)
	}
	if total != 1 {
		t.Fatalf("首次应转发 1 条且重启后不重复，实际发送 %d 条", total)
	}
}
