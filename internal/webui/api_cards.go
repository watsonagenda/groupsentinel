package webui

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/watsonagenda/groupsentinel/internal/store"
)

// ---------- 消息卡片 ----------

// allowSet 返回当前监控白名单的群号集合。看板、待定队列与效果检查只展示白名单内的群：
// 即便历史数据里留有旧版本（v0.2 之前白名单只是判定门槛、不是存储门槛）遗留的其他群消息，
// 面板也不会把它们展示出来——「只监控指定群」在显示层的兜底。
func (s *Server) allowSet() map[string]bool {
	m := make(map[string]bool, len(s.o.Cfg.Rules.GroupAllowlist))
	for _, id := range s.o.Cfg.Rules.GroupAllowlist {
		m[id] = true
	}
	return m
}

func (s *Server) handleMessages(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := 300
	if v := q.Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= 2000 {
			limit = n
		}
	}
	sessionID := q.Get("session_id")
	var records []store.Record
	if sessionID != "" {
		ts, ok := s.o.Train.Session()
		if !ok || ts.ID != sessionID {
			writeErr(w, http.StatusNotFound, "训练会话不存在")
			return
		}
		records = s.o.Store.MessagesInRange(ts.StartSeq, ts.EndSeq)
		{
			allow := s.allowSet()
			kept := make([]store.Record, 0, len(records))
			for _, rec := range records {
				if allow[rec.GroupID] {
					kept = append(kept, rec)
				}
			}
			records = kept
		}
		if len(records) > limit {
			records = records[len(records)-limit:]
		}
	} else {
		// 看板：按时间范围取常规运行的消息（训练会话的消息不进看板）
		hours := 0
		if v := q.Get("hours"); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n >= 0 && n <= 8760 {
				hours = n
			}
		}
		cutoff := int64(0)
		if hours > 0 {
			cutoff = time.Now().Add(-time.Duration(hours) * time.Hour).Unix()
		}
		pool := s.o.Store.RecentMessages(0) // 内存窗口全量（≤2 万条），本地量级足够
		allow := s.allowSet()
		filtered := make([]store.Record, 0, limit)
		for _, rec := range pool {
			// 白名单过滤必须在截断之前：否则被移出的群会占掉 limit 配额，
			// 看板少返回监控群的卡片、与「范围内 N 条」对不上。
			if !allow[rec.GroupID] {
				continue
			}
			if rec.TrainSession != "" {
				continue
			}
			if cutoff > 0 && rec.TS < cutoff {
				continue
			}
			filtered = append(filtered, rec)
		}
		if len(filtered) > limit {
			filtered = filtered[len(filtered)-limit:]
		}
		records = filtered
	}
	_, verdicts := s.o.Store.Snapshot()
	labels := s.o.Store.LatestLabels()
	laneFilter := q.Get("lane")
	text := strings.ToLower(strings.TrimSpace(q.Get("q")))
	cards := make([]Card, 0, len(records))
	laneCounts := map[string]int{"defer": 0, "ignore": 0, "digest": 0, "forward": 0}
	for _, rec := range records {
		v, hasV := verdicts[rec.Seq]
		l, hasL := labels[rec.Seq]
		c := cardOf(rec, v, hasV, l, hasL)
		if laneFilter != "" && c.Lane != laneFilter {
			continue
		}
		if text != "" {
			if !strings.Contains(strings.ToLower(c.Text), text) &&
				!strings.Contains(strings.ToLower(c.SenderName), text) &&
				!strings.Contains(strings.ToLower(c.GroupName), text) {
				continue
			}
		}
		laneCounts[c.Lane]++
		cards = append(cards, c)
	}
	writeJSON(w, http.StatusOK, map[string]any{"cards": cards, "lane_counts": laneCounts})
}

// ---------- 待定队列（拿不准、未裁决、非训练） ----------

func (s *Server) handlePending(w http.ResponseWriter, r *http.Request) {
	records, verdicts := s.o.Store.Snapshot()
	labels := s.o.Store.LatestLabels()
	allow := s.allowSet()
	cards := make([]Card, 0, 30)
	for i := len(records) - 1; i >= 0 && len(cards) < 30; i-- {
		rec := records[i]
		if !allow[rec.GroupID] {
			continue
		}
		v, hasV := verdicts[rec.Seq]
		if !hasV || !v.Uncertain || v.Mode == "train" {
			continue
		}
		if _, hasL := labels[rec.Seq]; hasL {
			continue
		}
		cards = append(cards, cardOf(rec, v, true, store.LabelRecord{}, false))
	}
	writeJSON(w, http.StatusOK, map[string]any{"cards": cards})
}

// ---------- 人工裁决 ----------

type reviewReq struct {
	Seq      int64  `json:"seq"`
	Lane     string `json:"lane"`
	Category string `json:"category"`
	Note     string `json:"note"`
}

func (s *Server) handleReview(w http.ResponseWriter, r *http.Request) {
	var req reviewReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体需要是 JSON")
		return
	}
	if !validLane(req.Lane) {
		writeErr(w, http.StatusBadRequest, "lane 只能是 forward / digest / ignore / defer")
		return
	}
	rec, ok := s.findRecord(req.Seq)
	if !ok {
		writeErr(w, http.StatusNotFound, "消息不在当前窗口里")
		return
	}
	l := labelFor(rec, req.Lane, truncateRunes(strings.TrimSpace(req.Category), 20),
		truncateRunes(strings.TrimSpace(req.Note), 500), "webui")
	if err := s.o.Pipeline.AddReview(l); err != nil {
		writeErr(w, http.StatusInternalServerError, "记录失败："+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "seq": req.Seq, "lane": req.Lane})
}

type reviewBatchReq struct {
	Seqs []int64 `json:"seqs"`
	Lane string  `json:"lane"`
}

func (s *Server) handleReviewBatch(w http.ResponseWriter, r *http.Request) {
	var req reviewBatchReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体需要是 JSON")
		return
	}
	if !validLane(req.Lane) {
		writeErr(w, http.StatusBadRequest, "lane 只能是 forward / digest / ignore / defer")
		return
	}
	if len(req.Seqs) > 500 {
		req.Seqs = req.Seqs[:500]
	}
	idx, _, _ := s.snapshotIndex()
	updated, skipped := 0, 0
	for _, seq := range req.Seqs {
		rec, ok := idx[seq]
		if !ok {
			skipped++
			continue
		}
		if err := s.o.Pipeline.AddReview(labelFor(rec, req.Lane, "", "", "webui")); err != nil {
			writeErr(w, http.StatusInternalServerError, "记录失败："+err.Error())
			return
		}
		updated++
	}
	writeJSON(w, http.StatusOK, map[string]any{"updated": updated, "skipped": skipped})
}

type confirmAutoReq struct {
	Seqs []int64 `json:"seqs"`
}

// handleConfirmAuto 是「一键同意模型建议」：把模型建议落成显式确认，
// 但来源标为 webui-bulk——分析时不会被当成用户亲手裁决的样本（防止模型自我强化）。
func (s *Server) handleConfirmAuto(w http.ResponseWriter, r *http.Request) {
	var req confirmAutoReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体需要是 JSON")
		return
	}
	if len(req.Seqs) > 500 {
		req.Seqs = req.Seqs[:500]
	}
	idx, verdicts, _ := s.snapshotIndex()
	updated, skipped := 0, 0
	for _, seq := range req.Seqs {
		rec, ok := idx[seq]
		if !ok {
			skipped++
			continue
		}
		v, hasV := verdicts[seq]
		if !hasV || v.Uncertain {
			skipped++ // 模型自己都拿不准，没有可同意的「建议」
			continue
		}
		lane := laneForImportance(v.Importance)
		if err := s.o.Pipeline.AddReview(labelFor(rec, lane, "", "", "webui-bulk")); err != nil {
			writeErr(w, http.StatusInternalServerError, "记录失败："+err.Error())
			return
		}
		updated++
	}
	writeJSON(w, http.StatusOK, map[string]any{"updated": updated, "skipped": skipped})
}
