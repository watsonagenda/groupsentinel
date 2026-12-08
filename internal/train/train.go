// Package train 管理「采样训练」会话状态机。
//
// 状态流转：idle → collecting → reviewing → analyzing → done（aborted 为收集中止）。
// 会话窗口按入库 seq 区间界定：消息在 Ingest 时由 pipeline 打上会话 ID，
// 因此批量缓冲/重启都不会把边界搞错。
package train

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/watsonagenda/groupsentinel/internal/config"
	"github.com/watsonagenda/groupsentinel/internal/store"
)

var (
	// ErrAlreadyActive 表示已有进行中的会话。
	ErrAlreadyActive = errors.New("已有进行中的训练会话")
	// ErrNoActive 表示没有可操作的会话。
	ErrNoActive = errors.New("没有进行中的训练会话")
)

type Manager struct {
	mu       sync.Mutex
	st       *store.Store
	cfg      config.Train
	session  store.TrainSession
	have     bool
	collected int
}

func NewManager(st *store.Store, cfg config.Train) *Manager {
	m := &Manager{st: st, cfg: cfg}
	if ts, ok, err := st.LoadTrainSession(); err == nil && ok {
		m.session, m.have = ts, true
	}
	m.initCollected()
	return m
}

// initCollected 在重启后恢复收集计数（按窗口实际条数）。
func (m *Manager) initCollected() {
	if !m.have || m.session.Status != "collecting" {
		return
	}
	m.collected = m.st.CountInRange(m.session.StartSeq, 0)
}

// Session 返回当前（最近）会话。
func (m *Manager) Session() (store.TrainSession, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.session, m.have
}

// Collected 返回当前会话已经收集的消息条数。
func (m *Manager) Collected() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.collected
}

// Start 开始新的采样会话（要求调用方已确认 dry_run=true 等前置条件）。
func (m *Manager) Start(targetCount, targetHours int) (store.TrainSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.have {
		switch m.session.Status {
		case "collecting", "reviewing", "analyzing":
			return m.session, ErrAlreadyActive
		}
	}
	if targetCount <= 0 {
		targetCount = m.cfg.TargetCount
	}
	if targetHours <= 0 {
		targetHours = m.cfg.TargetHours
	}
	if targetCount > m.cfg.MaxCount {
		targetCount = m.cfg.MaxCount
	}
	if targetCount < 10 {
		targetCount = 10
	}
	if targetHours < 1 {
		targetHours = 1
	}
	ts := store.TrainSession{
		ID:          fmt.Sprintf("tr_%s", time.Now().Format("20060102_150405")),
		Status:      "collecting",
		StartSeq:    m.st.LastSeq(),
		TargetCount: targetCount,
		TargetHours: targetHours,
		StartedAt:   time.Now().Unix(),
	}
	if err := m.st.SaveTrainSession(ts); err != nil {
		return ts, err
	}
	m.session, m.have, m.collected = ts, true, 0
	return ts, nil
}

// ActiveSessionID 供 pipeline.TrainSessionFor 使用：收集中返回会话 ID，否则空串。
func (m *Manager) ActiveSessionID() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.have && m.session.Status == "collecting" {
		return m.session.ID
	}
	return ""
}

// NoteIngest 在一条消息入库后调用；到量自动转入审阅。
func (m *Manager) NoteIngest() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.have || m.session.Status != "collecting" {
		return
	}
	m.collected++
	if m.collected >= m.session.TargetCount {
		m.finalizeLocked(time.Now())
	}
}

// Tick 由 app 的定时器调用：超时自动结束收集。
func (m *Manager) Tick(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.have && m.session.Status == "collecting" {
		if now.Unix() >= m.session.StartedAt+int64(m.session.TargetHours)*3600 {
			m.finalizeLocked(now)
		}
	}
}

// Stop 提前结束收集，进入审阅。
func (m *Manager) Stop() (store.TrainSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.have || m.session.Status != "collecting" {
		return m.session, ErrNoActive
	}
	m.finalizeLocked(time.Now())
	return m.session, nil
}

// Abandon 放弃收集中的会话。
func (m *Manager) Abandon() (store.TrainSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.have || (m.session.Status != "collecting" && m.session.Status != "reviewing") {
		return m.session, ErrNoActive
	}
	m.session.Status = "aborted"
	m.session.StoppedAt = time.Now().Unix()
	if err := m.st.SaveTrainSession(m.session); err != nil {
		return m.session, err
	}
	return m.session, nil
}

// MarkAnalyzing / MarkDone 推进审阅之后的生命周期。
func (m *Manager) MarkAnalyzing() error {
	return m.setStatus("analyzing", "reviewing")
}

func (m *Manager) MarkDone() error {
	return m.setStatus("done", "analyzing")
}

func (m *Manager) setStatus(to, from string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.have || m.session.Status != from {
		return ErrNoActive
	}
	m.session.Status = to
	return m.st.SaveTrainSession(m.session)
}

func (m *Manager) finalizeLocked(now time.Time) {
	m.session.Status = "reviewing"
	m.session.EndSeq = m.st.LastSeq()
	m.session.StoppedAt = now.Unix()
	_ = m.st.SaveTrainSession(m.session)
}
