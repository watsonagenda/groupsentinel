// Package store 提供 append-only 的本地存储。
//
// 五个 NDJSON 文件 + 两个状态文件：
//   messages.ndjson 原始消息（只追加，不可变）
//   verdicts.ndjson 判定结果（读取时同 seq 后写覆盖）
//   labels.ndjson   人工标注/纠正（读取时同 seq 后写覆盖）
//   rules.ndjson    动态规则（读取时按 ID 折叠）
//   analysis.ndjson 分析产物（读取时按 ID 折叠）
//   train_session.json  当前/最近一次训练会话（单对象，原子重写）
//   profile.md      个性化画像（文本，原子重写）
//
// 个人用量级（每天千条）下，内存窗口 + 全量扫描足够快，换来了零依赖与可人工检视。
package store

import (
	"bufio"
	"bytes"
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

// tailCap 是常驻内存的最近消息窗口大小（覆盖约 2–4 周用量），更早数据走文件回退扫描。
const tailCap = 20000

type Record struct {
	Seq          int64  `json:"seq"`
	Uid          string `json:"uid"`
	Source       string `json:"source"`
	GroupID      string `json:"group_id"`
	GroupName    string `json:"group_name"`
	SenderID     string `json:"sender_id"`
	SenderName   string `json:"sender_name"`
	Text         string `json:"text"`
	AtMe         bool   `json:"at_me,omitempty"`
	TrainSession string `json:"train_session,omitempty"` // 训练会话 ID（空=常规运行）
	TS           int64  `json:"ts"`
	StoredAt     int64  `json:"stored_at"`
}

type Verdict struct {
	Seq        int64   `json:"seq"`
	Importance int     `json:"importance"` // 3 立即转发 / 2 进日报 / 1 记录但忽略
	Category   string  `json:"category,omitempty"`
	Reason     string  `json:"reason,omitempty"`
	By         string  `json:"by,omitempty"`      // rule / llm / fallback / off
	Mode       string  `json:"mode,omitempty"`    // ""=常规运行；"train"=训练初判
	Uncertain  bool    `json:"uncertain,omitempty"` // 模型拿不准：一律按重要度 2 处理，进待定队列
	Confidence float64 `json:"confidence,omitempty"`
	TS         int64   `json:"ts,omitempty"`

	// 活动偏好与核实（v0.4）。旧记录缺这些字段读作零值，展示层按「未知」处理。
	ActivityKind string `json:"activity_kind,omitempty"` // direct_claim / keyword_search / reservation / checkin / complex_spend / other
	Effort       string `json:"effort,omitempty"`        // low / medium / high
	Fragment     bool   `json:"fragment,omitempty"`      // 同一活动的补充碎片，不单独转发
	Forwarded    bool   `json:"forwarded,omitempty"`     // 已在正式模式成功外发（演练/限流不标记）
	VerifyStatus string `json:"verify_status,omitempty"` // ok / suspect / error / quota
	VerifyNote   string `json:"verify_note,omitempty"`   // 核实结论（含价格线索）
}

// LabelRecord 是人给出的最终裁决（同类记录以最后一条为准）。
// Label 字段保留 v0.1 语义（"重要"/"不重要"），新记录用 Lane/Importance 表达。
type LabelRecord struct {
	Seq        int64  `json:"seq"`
	Label      string `json:"label,omitempty"`
	Lane       string `json:"lane,omitempty"` // ignore / digest / forward / defer
	Importance int    `json:"importance,omitempty"`
	Category   string `json:"category,omitempty"`
	Note       string `json:"note,omitempty"` // 用户解释，是分析最有价值的输入
	By         string `json:"by,omitempty"`   // command / webui / webui-bulk
	Mode       string `json:"mode,omitempty"` // train / live
	SessionID  string `json:"session_id,omitempty"`
	TS         int64  `json:"ts"`
}

// ResolvedImportance 兼容 v0.1 只写 label 的旧记录。
func (l LabelRecord) ResolvedImportance() int {
	if l.Importance != 0 {
		return l.Importance
	}
	switch l.Label {
	case "重要":
		return 3
	case "不重要", "垃圾", "忽略":
		return 1
	}
	return 0
}

// ResolvedLane 归一为 FourLane 语义；defer 表示"用户也拿不准"。
func (l LabelRecord) ResolvedLane() string {
	if l.Lane != "" {
		return l.Lane
	}
	switch l.ResolvedImportance() {
	case 3:
		return "forward"
	case 2:
		return "digest"
	case 1:
		return "ignore"
	}
	return "defer"
}

type RuleRecord struct {
	ID          string   `json:"id,omitempty"`
	Kind        string   `json:"kind"` // drop / keep / hint
	Pattern     string   `json:"pattern,omitempty"`
	Title       string   `json:"title,omitempty"`
	Description string   `json:"description,omitempty"` // hint 的自然语言规则
	Condition   string   `json:"condition,omitempty"`
	Exception   string   `json:"exception,omitempty"`
	Scope       string   `json:"scope,omitempty"` // "*" 或逗号分隔群号
	Source      string   `json:"source,omitempty"` // config/command/analysis/webui/assistant
	Examples    []string `json:"examples,omitempty"`
	Disabled    bool     `json:"disabled,omitempty"`
	Deleted     bool     `json:"deleted,omitempty"`
	TS          int64    `json:"ts"`
}

// TrainSession 是采样训练会话（train_session.json）。
type TrainSession struct {
	ID          string `json:"id"`
	Status      string `json:"status"` // collecting / reviewing / analyzing / done / aborted
	StartSeq    int64  `json:"start_seq"`
	EndSeq      int64  `json:"end_seq,omitempty"`
	TargetCount int    `json:"target_count"`
	TargetHours int    `json:"target_hours"`
	StartedAt   int64  `json:"started_at"`
	StoppedAt   int64  `json:"stopped_at,omitempty"`
}

// ExampleRecord 是分析产出的参考例子。
type ExampleRecord struct {
	Seq   int64  `json:"seq,omitempty"`
	Text  string `json:"text"`
	Label string `json:"label,omitempty"`
	Note  string `json:"note,omitempty"`
}

// AnalysisRecord 是分析任务产物（analysis.ndjson，按 ID 折叠）。
type AnalysisRecord struct {
	ID         string          `json:"id"`
	SessionID  string          `json:"session_id,omitempty"`
	CreatedAt  int64           `json:"created_at"`
	Model      string          `json:"model,omitempty"`
	Profile    string          `json:"profile,omitempty"`
	Rules      []RuleRecord    `json:"rules,omitempty"`
	Examples   []ExampleRecord `json:"examples,omitempty"`
	InputSeqs  []int64         `json:"input_seqs,omitempty"`
	InputCount int             `json:"input_count,omitempty"`
	Raw        string          `json:"raw,omitempty"`
	Accepted   bool            `json:"accepted,omitempty"`
	AcceptedAt int64           `json:"accepted_at,omitempty"`
}

type Store struct {
	dir string

	mu       sync.RWMutex
	seq      int64
	seen     map[string]bool
	tail     []Record
	verdicts map[int64]Verdict
	labelsBy map[int64]LabelRecord
	rulesRaw []RuleRecord

	messages     *os.File
	verdictsFile *os.File
	labelsFile   *os.File
	rulesFile    *os.File
	analysisFile *os.File
}

func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	s := &Store{
		dir:      dir,
		seen:     make(map[string]bool),
		verdicts: make(map[int64]Verdict),
		labelsBy: make(map[int64]LabelRecord),
	}
	if err := s.loadExisting(); err != nil {
		return nil, err
	}
	for _, spec := range []struct {
		name string
		dst  **os.File
	}{
		{"messages.ndjson", &s.messages},
		{"verdicts.ndjson", &s.verdictsFile},
		{"labels.ndjson", &s.labelsFile},
		{"rules.ndjson", &s.rulesFile},
		{"analysis.ndjson", &s.analysisFile},
	} {
		f, err := os.OpenFile(filepath.Join(dir, spec.name), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return nil, fmt.Errorf("打开 %s: %w", spec.name, err)
		}
		*spec.dst = f
	}
	return s, nil
}

// Dir 返回数据目录（WebUI 的 token/画像等文件也放这里）。
func (s *Store) Dir() string { return s.dir }

func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var firstErr error
	for _, f := range []*os.File{s.messages, s.verdictsFile, s.labelsFile, s.rulesFile, s.analysisFile} {
		if f != nil {
			if err := f.Close(); err != nil && firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

// loadExisting 启动时扫描既有文件，恢复全部内存状态。
func (s *Store) loadExisting() error {
	records, err := readJSONLines[Record](filepath.Join(s.dir, "messages.ndjson"))
	if err != nil {
		return err
	}
	for _, r := range records {
		if r.Seq > s.seq {
			s.seq = r.Seq
		}
		if r.Uid != "" {
			s.seen[r.Uid] = true
		}
	}
	if n := len(records); n > tailCap {
		records = records[n-tailCap:]
	}
	s.tail = records

	verdicts, err := readJSONLines[Verdict](filepath.Join(s.dir, "verdicts.ndjson"))
	if err != nil {
		return err
	}
	for _, v := range verdicts {
		s.verdicts[v.Seq] = v
	}

	labels, err := readJSONLines[LabelRecord](filepath.Join(s.dir, "labels.ndjson"))
	if err != nil {
		return err
	}
	for _, l := range labels {
		s.labelsBy[l.Seq] = l
	}

	rules, err := readJSONLines[RuleRecord](filepath.Join(s.dir, "rules.ndjson"))
	if err != nil {
		return err
	}
	s.rulesRaw = rules
	return nil
}

// AppendMessage 追加一条原始消息；重复 uid 返回 -1（不重复入库）。
func (s *Store) AppendMessage(rec *Record) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if rec.Uid == "" {
		rec.Uid = recordUID(rec)
	}
	if s.seen[rec.Uid] {
		return -1, nil
	}
	s.seq++
	s.seen[rec.Uid] = true
	rec.Seq = s.seq
	rec.StoredAt = time.Now().Unix()
	if err := writeJSONLine(s.messages, rec); err != nil {
		return s.seq, err
	}
	s.tail = append(s.tail, *rec)
	if len(s.tail) > tailCap {
		s.tail = append(s.tail[:0], s.tail[len(s.tail)-tailCap:]...)
	}
	return s.seq, nil
}

func recordUID(rec *Record) string {
	return fmt.Sprintf("%s:%s:%s:%d:%d", rec.Source, rec.GroupID, rec.SenderID, rec.TS,
		crc32.ChecksumIEEE([]byte(rec.Text)))
}

func (s *Store) AppendVerdict(v Verdict) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v.TS == 0 {
		v.TS = time.Now().Unix()
	}
	if err := writeJSONLine(s.verdictsFile, v); err != nil {
		return err
	}
	s.verdicts[v.Seq] = v
	return nil
}

// AppendLabel 是 v0.1 兼容入口（命令「重要/垃圾」）。
func (s *Store) AppendLabel(seq int64, label string) error {
	l := LabelRecord{Seq: seq, Label: label}
	switch label {
	case "重要":
		l.Lane, l.Importance = "forward", 3
	case "不重要", "垃圾", "忽略":
		l.Lane, l.Importance = "ignore", 1
	}
	return s.AppendReview(l)
}

// AppendReview 追加一条人工标注（同 seq 以最后一条为准）。
func (s *Store) AppendReview(l LabelRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l.TS == 0 {
		l.TS = time.Now().Unix()
	}
	if err := writeJSONLine(s.labelsFile, l); err != nil {
		return err
	}
	s.labelsBy[l.Seq] = l
	return nil
}

func (s *Store) AppendRule(kind, pattern string) error {
	return s.AppendRuleRecord(RuleRecord{Kind: kind, Pattern: pattern})
}

var ruleSeq int64

func newRuleID() string {
	n := atomic.AddInt64(&ruleSeq, 1)
	return fmt.Sprintf("r_%x_%d", time.Now().UnixNano(), n)
}

func legacyRuleID(kind, pattern string) string {
	h := sha1.Sum([]byte(kind + "\x00" + pattern))
	return fmt.Sprintf("legacy-%s-%x", kind, h[:4])
}

func (s *Store) AppendRuleRecord(r RuleRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.ID == "" {
		r.ID = newRuleID()
	}
	if r.TS == 0 {
		r.TS = time.Now().Unix()
	}
	if err := writeJSONLine(s.rulesFile, r); err != nil {
		return err
	}
	s.rulesRaw = append(s.rulesRaw, r)
	return nil
}

// RulesCurrent 返回折叠后的当前规则集（同 ID 后写覆盖，软删的记录跳过）。
func (s *Store) RulesCurrent() []RuleRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	idx := make(map[string]int)
	var out []RuleRecord
	for _, r := range s.rulesRaw {
		if r.ID == "" {
			r.ID = legacyRuleID(r.Kind, r.Pattern)
		}
		if i, ok := idx[r.ID]; ok {
			out[i] = r
			continue
		}
		idx[r.ID] = len(out)
		out = append(out, r)
	}
	filtered := out[:0]
	for _, r := range out {
		if !r.Deleted {
			filtered = append(filtered, r)
		}
	}
	return append([]RuleRecord(nil), filtered...)
}

// Snapshot 返回内存窗口内的消息与最新判定快照（供统计/日报/WebUI 用）。
func (s *Store) Snapshot() ([]Record, map[int64]Verdict) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	recs := append([]Record(nil), s.tail...)
	vs := make(map[int64]Verdict, len(s.verdicts))
	for k, v := range s.verdicts {
		vs[k] = v
	}
	return recs, vs
}

// RecentMessages 返回最近 n 条消息（窗口内）。
func (s *Store) RecentMessages(n int) []Record {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if n <= 0 || n > len(s.tail) {
		n = len(s.tail)
	}
	return append([]Record(nil), s.tail[len(s.tail)-n:]...)
}

// LastSeq 返回当前入库水位。
func (s *Store) LastSeq() int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.seq
}

// MessagesPage 按 seq 升序返回 afterSeq 之后的至多 limit 条消息；窗口外回退文件扫描。
func (s *Store) MessagesPage(afterSeq int64, limit int) []Record {
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	s.mu.RLock()
	tail := append([]Record(nil), s.tail...)
	s.mu.RUnlock()
	if len(tail) > 0 && afterSeq+1 >= tail[0].Seq {
		out := make([]Record, 0, limit)
		for _, r := range tail {
			if r.Seq > afterSeq {
				out = append(out, r)
				if len(out) >= limit {
					break
				}
			}
		}
		return out
	}
	records, err := readJSONLines[Record](filepath.Join(s.dir, "messages.ndjson"))
	if err != nil {
		return nil
	}
	out := make([]Record, 0, limit)
	for _, r := range records {
		if r.Seq > afterSeq {
			out = append(out, r)
			if len(out) >= limit {
				break
			}
		}
	}
	return out
}

// MessagesInRange 返回 (fromSeq, toSeq] 区间内的消息；toSeq=0 表示到最新。
func (s *Store) MessagesInRange(fromSeq, toSeq int64) []Record {
	s.mu.RLock()
	tail := append([]Record(nil), s.tail...)
	s.mu.RUnlock()
	if len(tail) == 0 {
		return nil
	}
	if fromSeq < tail[0].Seq-1 {
		records, err := readJSONLines[Record](filepath.Join(s.dir, "messages.ndjson"))
		if err != nil {
			return nil
		}
		var out []Record
		for _, r := range records {
			if r.Seq > fromSeq && (toSeq == 0 || r.Seq <= toSeq) {
				out = append(out, r)
			}
		}
		return out
	}
	var out []Record
	for _, r := range tail {
		if r.Seq > fromSeq && (toSeq == 0 || r.Seq <= toSeq) {
			out = append(out, r)
		}
	}
	return out
}

// CountInRange 统计 (fromSeq, toSeq] 区间内的消息条数；toSeq=0 表示到最新。
func (s *Store) CountInRange(fromSeq, toSeq int64) int {
	s.mu.RLock()
	tail := append([]Record(nil), s.tail...)
	s.mu.RUnlock()
	if len(tail) == 0 {
		return 0
	}
	count := 0
	if fromSeq < tail[0].Seq-1 {
		records, err := readJSONLines[Record](filepath.Join(s.dir, "messages.ndjson"))
		if err != nil {
			return 0
		}
		for _, r := range records {
			if r.Seq > fromSeq && (toSeq == 0 || r.Seq <= toSeq) {
				count++
			}
		}
		return count
	}
	for _, r := range tail {
		if r.Seq > fromSeq && (toSeq == 0 || r.Seq <= toSeq) {
			count++
		}
	}
	return count
}

// VerdictSnapshot 返回最新判定副本。
func (s *Store) VerdictSnapshot() map[int64]Verdict {
	s.mu.RLock()
	defer s.mu.RUnlock()
	vs := make(map[int64]Verdict, len(s.verdicts))
	for k, v := range s.verdicts {
		vs[k] = v
	}
	return vs
}

// LatestLabels 返回每个 seq 的最新标注副本。
func (s *Store) LatestLabels() map[int64]LabelRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[int64]LabelRecord, len(s.labelsBy))
	for k, l := range s.labelsBy {
		out[k] = l
	}
	return out
}

// Labels 返回全部标注原始记录（含历史版本，供审计与测试）。
func (s *Store) Labels() ([]LabelRecord, error) {
	return readJSONLines[LabelRecord](filepath.Join(s.dir, "labels.ndjson"))
}

// Rules 返回全部规则原始记录（含历史版本）。
func (s *Store) Rules() ([]RuleRecord, error) {
	return readJSONLines[RuleRecord](filepath.Join(s.dir, "rules.ndjson"))
}

// Counts 统计 since 之后（不含训练数据）的消息分级情况。
func (s *Store) Counts(since int64) (map[string]int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := map[string]int{"total": 0, "immediate": 0, "digest": 0, "ignored": 0}
	for _, r := range s.tail {
		if r.TS < since {
			continue
		}
		v := s.verdicts[r.Seq]
		if v.Mode == "train" {
			continue
		}
		out["total"]++
		switch {
		case v.Importance >= 3:
			out["immediate"]++
		case v.Importance == 2:
			out["digest"]++
		default:
			out["ignored"]++
		}
	}
	return out, nil
}

// ReadAll 读出全部消息并按 verdict 覆盖（文件级兼容入口，低频路径）。
func (s *Store) ReadAll() ([]Record, map[int64]Verdict, error) {
	records, err := readJSONLines[Record](filepath.Join(s.dir, "messages.ndjson"))
	if err != nil {
		return nil, nil, err
	}
	verdicts, err := readJSONLines[Verdict](filepath.Join(s.dir, "verdicts.ndjson"))
	if err != nil {
		return nil, nil, err
	}
	bySeq := make(map[int64]Verdict, len(verdicts))
	for _, v := range verdicts {
		bySeq[v.Seq] = v
	}
	return records, bySeq, nil
}

// SaveTrainSession 原子写入训练会话状态。
func (s *Store) SaveTrainSession(ts TrainSession) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := json.MarshalIndent(ts, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(s.dir, "train_session.json"), append(data, '\n'))
}

// LoadTrainSession 读取训练会话；不存在时 ok=false。
func (s *Store) LoadTrainSession() (TrainSession, bool, error) {
	data, err := os.ReadFile(filepath.Join(s.dir, "train_session.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return TrainSession{}, false, nil
		}
		return TrainSession{}, false, err
	}
	var ts TrainSession
	if err := json.Unmarshal(data, &ts); err != nil {
		return TrainSession{}, false, err
	}
	return ts, true, nil
}

// AppendAnalysis 追加一条分析记录。
func (s *Store) AppendAnalysis(a AnalysisRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a.CreatedAt == 0 {
		a.CreatedAt = time.Now().Unix()
	}
	return writeJSONLine(s.analysisFile, a)
}

// foldAnalyses 按 ID 折叠（同 ID 后写覆盖），按创建时间升序返回。
func (s *Store) foldAnalyses() ([]AnalysisRecord, error) {
	raw, err := readJSONLines[AnalysisRecord](filepath.Join(s.dir, "analysis.ndjson"))
	if err != nil {
		return nil, err
	}
	idx := make(map[string]int)
	var out []AnalysisRecord
	for _, a := range raw {
		if i, ok := idx[a.ID]; ok {
			out[i] = a
			continue
		}
		idx[a.ID] = len(out)
		out = append(out, a)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].CreatedAt < out[j-1].CreatedAt; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out, nil
}

// LatestAnalysis 返回最新一条分析记录。
func (s *Store) LatestAnalysis() (AnalysisRecord, bool, error) {
	all, err := s.foldAnalyses()
	if err != nil || len(all) == 0 {
		return AnalysisRecord{}, false, err
	}
	return all[len(all)-1], true, nil
}

// AnalysisByID 按 ID 返回分析记录。
func (s *Store) AnalysisByID(id string) (AnalysisRecord, bool, error) {
	all, err := s.foldAnalyses()
	if err != nil {
		return AnalysisRecord{}, false, err
	}
	for i := len(all) - 1; i >= 0; i-- {
		if all[i].ID == id {
			return all[i], true, nil
		}
	}
	return AnalysisRecord{}, false, nil
}

// SaveProfile 原子写入个性化画像正文。
func (s *Store) SaveProfile(text string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return writeFileAtomic(filepath.Join(s.dir, "profile.md"), []byte(text))
}

// LoadProfile 读取画像正文；不存在时 ok=false。
func (s *Store) LoadProfile() (string, bool, error) {
	data, err := os.ReadFile(filepath.Join(s.dir, "profile.md"))
	if err != nil {
		if os.IsNotExist(err) {
			return "", false, nil
		}
		return "", false, err
	}
	return string(data), true, nil
}

// DeleteProfile 删除生成画像；文件不存在视为已清空。
func (s *Store) DeleteProfile() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := os.Remove(filepath.Join(s.dir, "profile.md"))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func readJSONLines[T any](path string) ([]T, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()
	var out []T
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var item T
		if err := json.Unmarshal(line, &item); err != nil {
			continue // 单行损坏不拖垮整体
		}
		out = append(out, item)
	}
	return out, sc.Err()
}

func writeJSONLine(f *os.File, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	_, err = f.Write(data)
	return err
}
