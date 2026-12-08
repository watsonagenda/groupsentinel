// 本文件实现「效果检查」：模型自动分类 vs 用户最终裁决的一致性统计，
// 以及最危险的漏报/误报样例。数据全部来自本地已落库的判定与人工标签。
package webui

import (
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/watsonagenda/groupsentinel/internal/store"
)

// statsSample 是效果检查里的一条样例（漏报/误报）。
type statsSample struct {
	Seq        int64  `json:"seq"`
	Text       string `json:"text"`
	SenderName string `json:"sender_name,omitempty"`
	Suggested  string `json:"suggested"`
	Final      string `json:"final"`
}

// reviewStats 是看板「效果检查」的完整统计。
type reviewStats struct {
	ScopeHours int     `json:"scope_hours"` // 0=不限时间
	Total      int     `json:"total"`
	Reviewed   int     `json:"reviewed"` // 有人工标签（含批量同意）
	Unreviewed int     `json:"unreviewed"`
	Adjusted   int     `json:"adjusted"` // 可比样本中与模型建议不一致的
	Comparable int     `json:"comparable"`
	Agree      int     `json:"agree"`
	AgreeRate  float64 `json:"agree_rate"`

	UncertainPending int `json:"uncertain_pending"` // 拿不准且还没人裁决

	LaneCounts      map[string]int            `json:"lane_counts"`
	SuggestedCounts map[string]int            `json:"suggested_counts"`
	Matrix          map[string]map[string]int `json:"matrix"` // 人工归属 -> 模型建议 -> 条数

	// Missed：模型说不用管（忽略/日报），用户改判更重要（日报/转发）——漏报。
	Missed      []statsSample `json:"missed"`
	MissedCount int           `json:"missed_count"`
	// FalsePositive：模型建议转发，用户改判不重要——误报。
	FalsePositive      []statsSample `json:"false_positive"`
	FalsePositiveCount int           `json:"false_positive_count"`

	// Learnable 是当前可进入分析的确认样本数；MinConfirmed 是门槛。
	Learnable    int `json:"learnable"`
	MinConfirmed int `json:"min_confirmed"`
}

func (s *Server) handleReviewStats(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	hours := 24
	if v := q.Get("hours"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 && n <= 8760 {
			hours = n
		}
	}
	limit := 1000
	if v := q.Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= 2000 {
			limit = n
		}
	}
	cutoff := int64(0)
	if hours > 0 {
		cutoff = time.Now().Add(-time.Duration(hours) * time.Hour).Unix()
	}

	records, verdicts := s.o.Store.Snapshot()
	labels := s.o.Store.LatestLabels()
	st := reviewStats{
		ScopeHours:      hours,
		LaneCounts:      map[string]int{"defer": 0, "ignore": 0, "digest": 0, "forward": 0},
		SuggestedCounts: map[string]int{"defer": 0, "ignore": 0, "digest": 0, "forward": 0, "none": 0},
		Matrix:          map[string]map[string]int{},
		Missed:          []statsSample{},
		FalsePositive:   []statsSample{},
		MinConfirmed:    s.o.Cfg.Train.MinConfirmed,
	}

	allow := s.allowSet()
	var scoped []store.Record
	for _, rec := range records {
		if rec.TrainSession != "" {
			continue
		}
		if !allow[rec.GroupID] {
			continue
		}
		if cutoff > 0 && rec.TS < cutoff {
			continue
		}
		scoped = append(scoped, rec)
	}
	if len(scoped) > limit {
		scoped = scoped[len(scoped)-limit:]
	}

	for _, rec := range scoped {
		v, hasV := verdicts[rec.Seq]
		l, hasL := labels[rec.Seq]
		st.Total++

		suggested := ""
		if hasV {
			if v.Uncertain {
				suggested = "defer"
			} else {
				suggested = laneForImportance(v.Importance)
			}
			st.SuggestedCounts[suggested]++
		} else {
			st.SuggestedCounts["none"]++
		}

		final := "defer"
		userLane := ""
		if hasL {
			userLane = l.ResolvedLane()
			if userLane == "" {
				userLane = "defer"
			}
			final = userLane
		} else if hasV && !v.Uncertain {
			final = suggested
		}
		st.LaneCounts[final]++

		if hasL {
			st.Reviewed++
		} else {
			st.Unreviewed++
			if hasV && v.Uncertain {
				st.UncertainPending++
			}
		}

		// 只有「用户明确裁决（非 defer）」且「模型给了明确建议（非拿不准）」才可比。
		if !hasL || userLane == "defer" || !hasV || v.Uncertain {
			continue
		}
		st.Comparable++
		row := st.Matrix[userLane]
		if row == nil {
			row = map[string]int{}
			st.Matrix[userLane] = row
		}
		row[suggested]++
		if userLane == suggested {
			st.Agree++
			continue
		}
		st.Adjusted++
		ref := statsSample{
			Seq:        rec.Seq,
			Text:       truncateRunes(rec.Text, 80),
			SenderName: rec.SenderName,
			Suggested:  suggested,
			Final:      userLane,
		}
		missed := (suggested == "ignore" && userLane == "forward") ||
			(suggested == "ignore" && userLane == "digest") ||
			(suggested == "digest" && userLane == "forward")
		if missed {
			st.Missed = append(st.Missed, ref)
		}
		if suggested == "forward" && (userLane == "ignore" || userLane == "digest") {
			st.FalsePositive = append(st.FalsePositive, ref)
		}
	}
	if st.Comparable > 0 {
		st.AgreeRate = float64(st.Agree) / float64(st.Comparable)
	}
	st.MissedCount = len(st.Missed)
	st.FalsePositiveCount = len(st.FalsePositive)
	recent := func(in []statsSample) []statsSample {
		sort.Slice(in, func(i, j int) bool { return in[i].Seq > in[j].Seq })
		if len(in) > 8 {
			in = in[:8]
		}
		return in
	}
	st.Missed = recent(st.Missed)
	st.FalsePositive = recent(st.FalsePositive)
	st.Learnable = len(s.o.Analyze.Samples("", 0))
	writeJSON(w, http.StatusOK, st)
}
