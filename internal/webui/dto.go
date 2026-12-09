package webui

import (
	"github.com/watsonagenda/groupsentinel/internal/store"
)

// Card 是「消息 + 模型判定 + 人工裁决」的合并视图，前端卡片的最小单位。
type Card struct {
	Seq         int64   `json:"seq"`
	Text        string  `json:"text"`
	GroupID     string  `json:"group_id,omitempty"`
	GroupName   string  `json:"group_name,omitempty"`
	SenderID    string  `json:"sender_id,omitempty"`
	SenderName  string  `json:"sender_name,omitempty"`
	AtMe        bool    `json:"at_me,omitempty"`
	TS          int64   `json:"ts"`
	TrainSession string `json:"train_session,omitempty"`

	// Lane 是卡片当前所在泳道：ignore / digest / forward / defer（待定）。
	Lane string `json:"lane"`
	// State：pending（模型还没看）/ suggested（有模型建议未确认）/ confirmed（用户裁决过）。
	State string `json:"state"`

	Importance  int     `json:"importance,omitempty"` // 生效重要度：用户裁决优先
	// SuggestedLane 是模型原始建议（不随人工裁决变化），供看板展示与效果检查用。
	SuggestedLane       string `json:"suggested_lane,omitempty"`
	SuggestedImportance int    `json:"suggested_importance,omitempty"`
	Category    string  `json:"category,omitempty"`
	Reason      string  `json:"reason,omitempty"`
	Uncertain   bool    `json:"uncertain,omitempty"`
	Confidence  float64 `json:"confidence,omitempty"`
	VerdictBy   string  `json:"verdict_by,omitempty"`
	Note        string  `json:"note,omitempty"`
	LabelBy     string  `json:"label_by,omitempty"`

	// 活动偏好与核实（v0.4）：activity_kind 供卡片徽标展示，verify_* 是转发前核实结论。
	ActivityKind string `json:"activity_kind,omitempty"`
	Effort       string `json:"effort,omitempty"`
	Fragment     bool   `json:"fragment,omitempty"`
	VerifyStatus string `json:"verify_status,omitempty"`
	VerifyNote   string `json:"verify_note,omitempty"`
}

func laneForImportance(imp int) string {
	switch {
	case imp >= 3:
		return "forward"
	case imp == 2:
		return "digest"
	case imp == 1:
		return "ignore"
	}
	return "defer"
}

func importanceForLane(lane string) int {
	switch lane {
	case "forward":
		return 3
	case "digest":
		return 2
	case "ignore":
		return 1
	}
	return 0 // defer
}

func validLane(lane string) bool {
	switch lane {
	case "forward", "digest", "ignore", "defer":
		return true
	}
	return false
}

// cardOf 合并三份数据；hasV/hasL 表示 verdict/label 是否存在（map 查找的 ok）。
func cardOf(r store.Record, v store.Verdict, hasV bool, l store.LabelRecord, hasL bool) Card {
	c := Card{
		Seq: r.Seq, Text: r.Text,
		GroupID: r.GroupID, GroupName: r.GroupName,
		SenderID: r.SenderID, SenderName: r.SenderName,
		AtMe: r.AtMe, TS: r.TS, TrainSession: r.TrainSession,
	}
	c.State = "pending"
	c.Lane = "defer"
	if hasV {
		c.State = "suggested"
		c.Importance = v.Importance
		c.SuggestedImportance = v.Importance
		if v.Uncertain {
			c.SuggestedLane = "defer"
		} else {
			c.SuggestedLane = laneForImportance(v.Importance)
		}
		c.Category = v.Category
		c.Reason = v.Reason
		c.Uncertain = v.Uncertain
		c.Confidence = v.Confidence
		c.VerdictBy = v.By
		c.ActivityKind = v.ActivityKind
		c.Effort = v.Effort
		c.Fragment = v.Fragment
		c.VerifyStatus = v.VerifyStatus
		c.VerifyNote = v.VerifyNote
		if v.Uncertain {
			c.Lane = "defer"
		} else {
			c.Lane = laneForImportance(v.Importance)
		}
	}
	if hasL {
		c.State = "confirmed"
		if lane := l.ResolvedLane(); lane != "" {
			c.Lane = lane
		}
		if imp := l.ResolvedImportance(); imp > 0 {
			c.Importance = imp
		}
		if l.Category != "" {
			c.Category = l.Category
		}
		c.Note = l.Note
		c.LabelBy = l.By
	}
	return c
}

// snapshotIndex 一次性取三份数据并建 seq 索引，供批量操作使用。
func (s *Server) snapshotIndex() (map[int64]store.Record, map[int64]store.Verdict, map[int64]store.LabelRecord) {
	records, verdicts := s.o.Store.Snapshot()
	labels := s.o.Store.LatestLabels()
	idx := make(map[int64]store.Record, len(records))
	for _, r := range records {
		idx[r.Seq] = r
	}
	return idx, verdicts, labels
}

// findRecord 在内存窗口里按 seq 找一条消息。
func (s *Server) findRecord(seq int64) (store.Record, bool) {
	records, _ := s.o.Store.Snapshot()
	for i := len(records) - 1; i >= 0; i-- {
		if records[i].Seq == seq {
			return records[i], true
		}
	}
	return store.Record{}, false
}

// labelFor 依据记录与车道构造一条 WebUI 人工裁决。
func labelFor(rec store.Record, lane, category, note, by string) store.LabelRecord {
	l := store.LabelRecord{
		Seq:      rec.Seq,
		Lane:     lane,
		Category: category,
		Note:     note,
		By:       by,
	}
	if lane != "defer" {
		l.Importance = importanceForLane(lane)
	}
	if rec.TrainSession != "" {
		l.Mode = "train"
		l.SessionID = rec.TrainSession
	} else {
		l.Mode = "live"
	}
	return l
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
