package train

import (
	"errors"
	"testing"
	"time"

	"github.com/watsonagenda/groupsentinel/internal/config"
	"github.com/watsonagenda/groupsentinel/internal/store"
)

func newTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("打开 store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func testCfg() config.Train {
	return config.Train{TargetCount: 100, TargetHours: 24, MaxCount: 1000, MinConfirmed: 30}
}

func seedMessage(t *testing.T, st *store.Store, text string) {
	t.Helper()
	if _, err := st.AppendMessage(&store.Record{
		Source: "test", GroupID: "1", SenderID: "2", Text: text,
		TS: time.Now().UnixNano(),
	}); err != nil {
		t.Fatalf("追加消息 %q: %v", text, err)
	}
}

func TestStartCollectFinalize(t *testing.T) {
	st := newTestStore(t)
	m := NewManager(st, testCfg())
	ts, err := m.Start(12, 24)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if ts.Status != "collecting" || ts.TargetCount != 12 {
		t.Fatalf("会话状态不对：%+v", ts)
	}
	if m.ActiveSessionID() != ts.ID {
		t.Fatalf("收集中应返回会话 ID，得到 %q", m.ActiveSessionID())
	}
	for i := 0; i < 11; i++ {
		m.NoteIngest()
	}
	if got := m.Collected(); got != 11 {
		t.Fatalf("计数 = %d，想要 11", got)
	}
	if s, _ := m.Session(); s.Status != "collecting" {
		t.Fatalf("未到量不应结束：%s", s.Status)
	}
	m.NoteIngest() // 第 12 条到量
	s, _ := m.Session()
	if s.Status != "reviewing" {
		t.Fatalf("到量应转审阅：%s", s.Status)
	}
	if m.ActiveSessionID() != "" {
		t.Fatalf("审阅中不应再收样")
	}
}

func TestStartClamps(t *testing.T) {
	st := newTestStore(t)
	m := NewManager(st, testCfg())
	ts, err := m.Start(5, 0) // 低于下限 10、时长用默认 24
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if ts.TargetCount != 10 || ts.TargetHours != 24 {
		t.Fatalf("钳制结果不对：count=%d hours=%d", ts.TargetCount, ts.TargetHours)
	}
	if _, err := m.Abandon(); err != nil {
		t.Fatalf("Abandon: %v", err)
	}
	ts, err = m.Start(5000, 1)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if ts.TargetCount != 1000 {
		t.Fatalf("应被 MaxCount 钳到 1000，得到 %d", ts.TargetCount)
	}
}

func TestTickTimeout(t *testing.T) {
	st := newTestStore(t)
	m := NewManager(st, testCfg())
	ts, err := m.Start(100, 1)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	m.Tick(time.Unix(ts.StartedAt+3599, 0))
	if s, _ := m.Session(); s.Status != "collecting" {
		t.Fatalf("未超时不应结束：%s", s.Status)
	}
	m.Tick(time.Unix(ts.StartedAt+3601, 0))
	s, _ := m.Session()
	if s.Status != "reviewing" || s.StoppedAt == 0 {
		t.Fatalf("超时应转审阅：%+v", s)
	}
}

func TestRestartResumesCollecting(t *testing.T) {
	st := newTestStore(t)
	m := NewManager(st, testCfg())
	ts, err := m.Start(12, 24)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	seedMessage(t, st, "甲")
	seedMessage(t, st, "乙")

	m2 := NewManager(st, testCfg())
	s2, ok := m2.Session()
	if !ok || s2.ID != ts.ID || s2.Status != "collecting" {
		t.Fatalf("重启后应恢复会话：%+v ok=%v", s2, ok)
	}
	if got := m2.Collected(); got != 2 {
		t.Fatalf("重启后计数应回填为 2，得到 %d", got)
	}
	if m2.ActiveSessionID() != ts.ID {
		t.Fatalf("恢复后应继续收样")
	}
}

func TestStartWhileActiveAndStop(t *testing.T) {
	st := newTestStore(t)
	m := NewManager(st, testCfg())
	if _, err := m.Start(20, 1); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if _, err := m.Start(20, 1); !errors.Is(err, ErrAlreadyActive) {
		t.Fatalf("重复 Start 应报 ErrAlreadyActive，得到 %v", err)
	}
	s, err := m.Stop()
	if err != nil || s.Status != "reviewing" {
		t.Fatalf("Stop: %v status=%s", err, s.Status)
	}
	if _, err := m.Stop(); !errors.Is(err, ErrNoActive) {
		t.Fatalf("再审阅状态下 Stop 应报 ErrNoActive，得到 %v", err)
	}
	if err := m.MarkAnalyzing(); err != nil {
		t.Fatalf("MarkAnalyzing: %v", err)
	}
	if err := m.MarkDone(); err != nil {
		t.Fatalf("MarkDone: %v", err)
	}
	if s, _ := m.Session(); s.Status != "done" {
		t.Fatalf("状态应为 done：%s", s.Status)
	}
	// done 状态不阻止开启新会话
	if _, err := m.Start(20, 1); err != nil {
		t.Fatalf("done 后应能开新会话：%v", err)
	}
}

func TestAbandonThenStart(t *testing.T) {
	st := newTestStore(t)
	m := NewManager(st, testCfg())
	if _, err := m.Start(20, 1); err != nil {
		t.Fatalf("Start: %v", err)
	}
	s, err := m.Abandon()
	if err != nil || s.Status != "aborted" {
		t.Fatalf("Abandon: %v status=%s", err, s.Status)
	}
	if _, err := m.Start(20, 1); err != nil {
		t.Fatalf("aborted 后应能开新会话：%v", err)
	}
}

func TestNoteIngestIgnoredWhenNotCollecting(t *testing.T) {
	st := newTestStore(t)
	m := NewManager(st, testCfg())
	m.NoteIngest() // 无会话：不应 panic
	m.Tick(time.Now())
	if _, ok := m.Session(); ok {
		t.Fatalf("空管理器不应有会话")
	}
}
