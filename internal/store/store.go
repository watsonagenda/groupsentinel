// Package store 提供 append-only 的本地存储。
//
// 四个 NDJSON 文件：
//   messages.ndjson 原始消息（只追加，不可变）
//   verdicts.ndjson 判定结果（后写覆盖读取时的同 seq 记录）
//   labels.ndjson   人工纠正
//   rules.ndjson    运行期添加的动态规则
// 个人用量级（每天千条）下，读时全量扫描足够快，且换来了零依赖和可人工检视。
package store

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type Record struct {
	Seq        int64  `json:"seq"`
	Uid        string `json:"uid"`
	Source     string `json:"source"`
	GroupID    string `json:"group_id"`
	GroupName  string `json:"group_name"`
	SenderID   string `json:"sender_id"`
	SenderName string `json:"sender_name"`
	Text       string `json:"text"`
	TS         int64  `json:"ts"`
	StoredAt   int64  `json:"stored_at"`
}

type Verdict struct {
	Seq        int64  `json:"seq"`
	Importance int    `json:"importance"` // 3 立即转发 / 2 进日报 / 1 记录但忽略
	Category   string `json:"category,omitempty"`
	Reason     string `json:"reason,omitempty"`
	By         string `json:"by,omitempty"` // rule / llm / fallback / off
}

type LabelRecord struct {
	Seq   int64  `json:"seq"`
	Label string `json:"label"`
	TS    int64  `json:"ts"`
}

type RuleRecord struct {
	Kind    string `json:"kind"` // drop / keep
	Pattern string `json:"pattern"`
	TS      int64  `json:"ts"`
}

type Store struct {
	dir string

	mu       sync.Mutex
	seq      int64
	seen     map[string]bool
	messages *os.File
	verdicts *os.File
	labels   *os.File
	rules    *os.File
}

func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	s := &Store{dir: dir, seen: make(map[string]bool)}
	if err := s.loadExisting(); err != nil {
		return nil, err
	}
	for _, spec := range []struct {
		name string
		dst  **os.File
	}{
		{"messages.ndjson", &s.messages},
		{"verdicts.ndjson", &s.verdicts},
		{"labels.ndjson", &s.labels},
		{"rules.ndjson", &s.rules},
	} {
		f, err := os.OpenFile(filepath.Join(dir, spec.name), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return nil, fmt.Errorf("打开 %s: %w", spec.name, err)
		}
		*spec.dst = f
	}
	return s, nil
}

func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var firstErr error
	for _, f := range []*os.File{s.messages, s.verdicts, s.labels, s.rules} {
		if f != nil {
			if err := f.Close(); err != nil && firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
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
	return s.seq, writeJSONLine(s.messages, rec)
}

// loadExisting 启动时扫描既有消息，恢复 seq 水位与 uid 去重集合。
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
	return nil
}

func recordUID(rec *Record) string {
	return fmt.Sprintf("%s:%s:%s:%d:%d", rec.Source, rec.GroupID, rec.SenderID, rec.TS,
		crc32.ChecksumIEEE([]byte(rec.Text)))
}

func (s *Store) AppendVerdict(v Verdict) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return writeJSONLine(s.verdicts, v)
}

func (s *Store) AppendLabel(seq int64, label string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return writeJSONLine(s.labels, LabelRecord{Seq: seq, Label: label, TS: time.Now().Unix()})
}

func (s *Store) AppendRule(kind, pattern string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return writeJSONLine(s.rules, RuleRecord{Kind: kind, Pattern: pattern, TS: time.Now().Unix()})
}

// ReadAll 读出全部消息并按 verdict 覆盖，用于状态与日报。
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

func (s *Store) Labels() ([]LabelRecord, error) {
	return readJSONLines[LabelRecord](filepath.Join(s.dir, "labels.ndjson"))
}

func (s *Store) Rules() ([]RuleRecord, error) {
	return readJSONLines[RuleRecord](filepath.Join(s.dir, "rules.ndjson"))
}

// Counts 统计 since 之后的消息分级情况。
func (s *Store) Counts(since int64) (map[string]int, error) {
	records, bySeq, err := s.ReadAll()
	if err != nil {
		return nil, err
	}
	out := map[string]int{"total": 0, "immediate": 0, "digest": 0, "ignored": 0}
	for _, r := range records {
		if r.TS < since {
			continue
		}
		out["total"]++
		switch v := bySeq[r.Seq]; {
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
