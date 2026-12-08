// Package analyze 编排「确认样本 → 分析 → 草稿 → 采纳」与确定性规则回放。
package analyze

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/watsonagenda/groupsentinel/internal/config"
	"github.com/watsonagenda/groupsentinel/internal/llm"
	"github.com/watsonagenda/groupsentinel/internal/store"
)

var (
	// ErrRunning 表示已有分析任务在跑。
	ErrRunning = errors.New("已有分析任务在进行中")
	// ErrInsufficient 表示已确认样本不足。
	ErrInsufficient = errors.New("已确认样本不足")
	// ErrNotFound 表示分析记录不存在。
	ErrNotFound = errors.New("分析记录不存在")
	// ErrAccepted 表示该分析已被采纳。
	ErrAccepted = errors.New("该分析已被采纳")
)

// Sample 是一条已确认样本（消息 + 人工标注 + 模型判定）。
type Sample struct {
	Record  store.Record
	Label   store.LabelRecord
	Verdict store.Verdict
}

// Job 是一次分析任务的运行状态（内存态，随进程重启丢弃）。
type Job struct {
	ID         string `json:"id"`
	Status     string `json:"status"` // running / done / failed
	Error      string `json:"error,omitempty"`
	StartedAt  int64  `json:"started_at"`
	FinishedAt int64  `json:"finished_at,omitempty"`
	AnalysisID string `json:"analysis_id,omitempty"`
}

// Service 持有分析任务状态，读写 store 中的分析产物。
type Service struct {
	st  *store.Store
	an  llm.Analyzer
	cfg *config.Config

	mu  sync.Mutex
	job *Job
}

func New(st *store.Store, an llm.Analyzer, cfg *config.Config) *Service {
	return &Service{st: st, an: an, cfg: cfg}
}

// Job 返回最近一次任务状态。
func (s *Service) Job() (Job, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.job == nil {
		return Job{}, false
	}
	return *s.job, true
}

// Samples 返回可用于分析的已确认样本：
// 排除「拿不准(defer)」与批量确认(webui-bulk)，只信用户逐条裁决过的标签。
// sessionID 非空时只取该训练会话窗口内的消息。
func (s *Service) Samples(sessionID string, limit int) []Sample {
	var allow map[string]bool
	if s.cfg != nil {
		allow = make(map[string]bool, len(s.cfg.Rules.GroupAllowlist))
		for _, id := range s.cfg.Rules.GroupAllowlist {
			allow[id] = true
		}
	}
	records, verdicts := s.st.Snapshot()
	labels := s.st.LatestLabels()
	var out []Sample
	for _, r := range records {
		// 只取当前监控白名单内的群：移除某群后，它的旧标签既不该计入
		// 「可学习样本」，也不该被送去外部模型或随回放接口返回原文。
		if allow != nil && !allow[r.GroupID] {
			continue
		}
		if sessionID != "" && r.TrainSession != sessionID {
			continue
		}
		l, ok := labels[r.Seq]
		if !ok {
			continue
		}
		by := l.By
		if by == "" {
			by = "command" // v0.1 旧标注没有来源字段
		}
		if by == "webui-bulk" {
			continue // 批量确认不算"亲手确认"，避免模型自我强化
		}
		if l.ResolvedLane() == "defer" {
			continue
		}
		if l.ResolvedImportance() == 0 {
			continue
		}
		out = append(out, Sample{Record: r, Label: l, Verdict: verdicts[r.Seq]})
	}
	if limit > 0 && len(out) > limit {
		out = pickBalanced(out, limit)
	}
	return out
}

// pickBalanced 分层抽样：先保留全部带备注的（≤60 条），再按重要度 3/2/1 分桶轮转补齐。
func pickBalanced(in []Sample, limit int) []Sample {
	var chosen []Sample
	seen := make(map[int64]bool, limit)
	noteCap := 60
	notes := 0
	for _, sm := range in {
		if strings.TrimSpace(sm.Label.Note) != "" && notes < noteCap && len(chosen) < limit {
			chosen = append(chosen, sm)
			seen[sm.Record.Seq] = true
			notes++
		}
	}
	buckets := map[int][]Sample{}
	for _, sm := range in {
		if seen[sm.Record.Seq] {
			continue
		}
		imp := sm.Label.ResolvedImportance()
		buckets[imp] = append(buckets[imp], sm)
	}
	for len(chosen) < limit {
		progress := false
		for _, imp := range []int{3, 2, 1} {
			if len(chosen) >= limit {
				break
			}
			if len(buckets[imp]) > 0 {
				chosen = append(chosen, buckets[imp][0])
				buckets[imp] = buckets[imp][1:]
				progress = true
			}
		}
		if !progress {
			break
		}
	}
	sort.Slice(chosen, func(i, j int) bool { return chosen[i].Record.Seq < chosen[j].Record.Seq })
	return chosen
}

func toCards(samples []Sample) []llm.ConfirmedCard {
	cards := make([]llm.ConfirmedCard, 0, len(samples))
	for _, sm := range samples {
		cards = append(cards, llm.ConfirmedCard{
			Seq:        sm.Record.Seq,
			Text:       sm.Record.Text,
			Group:      sm.Record.GroupName,
			Sender:     sm.Record.SenderName,
			Importance: sm.Label.ResolvedImportance(),
			Category:   sm.Label.Category,
			Note:       sm.Label.Note,
		})
	}
	return cards
}

// StartAnalyze 异步执行分析；样本不足时直接返回错误。
func (s *Service) StartAnalyze(sessionID string) (Job, error) {
	s.mu.Lock()
	if s.job != nil && s.job.Status == "running" {
		s.mu.Unlock()
		return Job{}, ErrRunning
	}
	s.mu.Unlock()

	samples := s.Samples(sessionID, s.cfg.LLM.AnalyzeMaxCards)
	if len(samples) < s.cfg.Train.MinConfirmed {
		return Job{}, fmt.Errorf("%w：%d/%d", ErrInsufficient, len(samples), s.cfg.Train.MinConfirmed)
	}
	job := &Job{
		ID:        fmt.Sprintf("an_%s", time.Now().Format("20060102_150405")),
		Status:    "running",
		StartedAt: time.Now().Unix(),
	}
	s.mu.Lock()
	s.job = job
	j := *job
	s.mu.Unlock()
	go s.run(sessionID, job.ID, samples)
	return j, nil
}

func (s *Service) run(sessionID, jobID string, samples []Sample) {
	finish := func(status, errMsg, analysisID string) {
		s.mu.Lock()
		if s.job != nil && s.job.ID == jobID {
			s.job.Status = status
			s.job.Error = errMsg
			s.job.FinishedAt = time.Now().Unix()
			s.job.AnalysisID = analysisID
		}
		s.mu.Unlock()
	}

	profile, _, _ := s.st.LoadProfile()
	if strings.TrimSpace(profile) == "" {
		profile = s.cfg.LLM.InterestProfile
	}
	var hints []string
	for _, r := range s.st.RulesCurrent() {
		if r.Kind == "hint" && !r.Disabled {
			parts := []string{r.Title, r.Description}
			hints = append(hints, strings.TrimSpace(strings.Join(parts, "：")))
		}
	}
	input := llm.AnalysisInput{
		ProfileHint: profile,
		Hints:       hints,
		Cards:       toCards(samples),
		MaxRules:    12,
		MaxExamples: 10,
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	out, err := s.an.Analyze(ctx, input)
	if err != nil {
		finish("failed", err.Error(), "")
		return
	}
	seqs := make([]int64, 0, len(samples))
	for _, sm := range samples {
		seqs = append(seqs, sm.Record.Seq)
	}
	rec := store.AnalysisRecord{
		ID:         jobID,
		SessionID:  sessionID,
		Model:      s.cfg.LLM.Model,
		Profile:    out.Profile,
		Rules:      draftsToRules(out.Rules),
		Examples:   out.FewShots,
		InputSeqs:  seqs,
		InputCount: len(samples),
		Raw:        out.Raw,
	}
	if err := s.st.AppendAnalysis(rec); err != nil {
		finish("failed", "写入分析结果失败："+err.Error(), "")
		return
	}
	finish("done", "", jobID)
}

func draftsToRules(drafts []llm.RuleDraft) []store.RuleRecord {
	out := make([]store.RuleRecord, 0, len(drafts))
	for _, d := range drafts {
		out = append(out, store.RuleRecord{
			Kind:        d.Kind,
			Pattern:     d.Pattern,
			Title:       d.Title,
			Description: d.Description,
			Condition:   d.Condition,
			Exception:   d.Exception,
			Scope:       d.Scope,
			Source:      "analysis",
			Examples:    d.Examples,
			Disabled:    true, // 草稿一律停用，启用是用户的显式动作
		})
	}
	return out
}

// AcceptResult 是采纳分析产物的结果。
type AcceptResult struct {
	ProfileSaved bool
	Profile      string
	RulesCreated []store.RuleRecord
}

// Accept 采纳分析：写画像、按序号创建规则（默认停用），标记记录已采纳。
func (s *Service) Accept(id string, applyProfile bool, ruleIdxs []int, enable bool) (AcceptResult, error) {
	rec, ok, err := s.st.AnalysisByID(id)
	if err != nil {
		return AcceptResult{}, err
	}
	if !ok {
		return AcceptResult{}, ErrNotFound
	}
	if rec.Accepted {
		return AcceptResult{}, ErrAccepted
	}
	var res AcceptResult
	if applyProfile && strings.TrimSpace(rec.Profile) != "" {
		if err := s.st.SaveProfile(rec.Profile); err != nil {
			return res, err
		}
		res.ProfileSaved = true
		res.Profile = rec.Profile
	}
	for _, idx := range ruleIdxs {
		if idx < 0 || idx >= len(rec.Rules) {
			continue
		}
		r := rec.Rules[idx]
		if r.Kind == "drop" || r.Kind == "keep" {
			if _, err := regexp.Compile(r.Pattern); err != nil {
				continue // 无效正则跳过，不阻断整次采纳
			}
		}
		r.ID = ""
		r.Disabled = !enable
		if r.Source == "" {
			r.Source = "analysis"
		}
		if err := s.st.AppendRuleRecord(r); err != nil {
			return res, err
		}
		res.RulesCreated = append(res.RulesCreated, r)
	}
	rec.Accepted = true
	rec.AcceptedAt = time.Now().Unix()
	if err := s.st.AppendAnalysis(rec); err != nil {
		return res, err
	}
	return res, nil
}
