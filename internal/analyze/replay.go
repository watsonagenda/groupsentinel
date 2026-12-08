// 本文件实现确定性规则回放：把候选/生效规则跑在已确认样本上，
// 给出命中、误伤与覆盖率——让"这条规则会误伤多少你标过的消息"可见。
package analyze

import (
	"fmt"
	"regexp"

	"github.com/watsonagenda/groupsentinel/internal/llm"
	"github.com/watsonagenda/groupsentinel/internal/store"
)

// SampleRef 是回放命中样例的引用。
type SampleRef struct {
	Seq             int64  `json:"seq"`
	Text            string `json:"text"`
	LabelImportance int    `json:"label_importance"`
}

// ReplayResult 是单条规则的回放统计。
type ReplayResult struct {
	Source              string      `json:"source"` // rule:<id> / draft:<idx>
	Kind                string      `json:"kind"`
	Title               string      `json:"title"`
	Replayable          bool        `json:"replayable"` // hint 规则无法确定性回放
	Hits                int         `json:"hits"`
	HitPositive         int         `json:"hit_positive"`
	HitNegative         int         `json:"hit_negative"`
	Precision           float64     `json:"precision"`
	Coverage            float64     `json:"coverage"`
	HitSamples          []SampleRef `json:"hit_samples,omitempty"`
	FalsePositiveSample []SampleRef `json:"false_positive_samples,omitempty"`
	Warnings            []string    `json:"warnings,omitempty"`
}

// Replay 回放指定规则（规则库 ID）与草稿（来自分析/助理的临时规则）。
func (s *Service) Replay(ruleIDs []string, drafts []llm.RuleDraft, sampleLimit int) []ReplayResult {
	if sampleLimit <= 0 || sampleLimit > 2000 {
		sampleLimit = 500
	}
	samples := s.Samples("", sampleLimit)
	var out []ReplayResult
	if len(ruleIDs) > 0 {
		current := make(map[string]store.RuleRecord)
		for _, r := range s.st.RulesCurrent() {
			current[r.ID] = r
		}
		for _, id := range ruleIDs {
			if r, ok := current[id]; ok {
				out = append(out, replayRule("rule:"+id, r.Kind, r.Title, r.Pattern, samples))
			}
		}
	}
	for i, d := range drafts {
		out = append(out, replayRule(fmt.Sprintf("draft:%d", i), d.Kind, d.Title, d.Pattern, samples))
	}
	return out
}

func replayRule(source, kind, title, pattern string, samples []Sample) ReplayResult {
	res := ReplayResult{Source: source, Kind: kind, Title: title, Replayable: kind == "drop" || kind == "keep"}
	if !res.Replayable {
		res.Warnings = append(res.Warnings, "提示型规则由模型解释执行，无法在本地精确回放")
		return res
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		res.Replayable = false
		res.Warnings = append(res.Warnings, "正则无效："+err.Error())
		return res
	}
	positives, negatives := 0, 0
	for _, sm := range samples {
		imp := sm.Label.ResolvedImportance()
		positive := imp >= 2
		if positive {
			positives++
		} else {
			negatives++
		}
		if !re.MatchString(sm.Record.Text) {
			continue
		}
		res.Hits++
		ref := SampleRef{Seq: sm.Record.Seq, Text: truncateRunes(sm.Record.Text, 120), LabelImportance: imp}
		if positive {
			res.HitPositive++
			if len(res.FalsePositiveSample) < 5 {
				res.FalsePositiveSample = append(res.FalsePositiveSample, ref)
			}
		} else {
			res.HitNegative++
			if len(res.HitSamples) < 5 {
				res.HitSamples = append(res.HitSamples, ref)
			}
		}
	}
	if res.Hits > 0 {
		if kind == "drop" {
			res.Precision = float64(res.HitNegative) / float64(res.Hits)
		} else {
			res.Precision = float64(res.HitPositive) / float64(res.Hits)
		}
	}
	if kind == "drop" && negatives > 0 {
		res.Coverage = float64(res.HitNegative) / float64(negatives)
	}
	if kind == "keep" && positives > 0 {
		res.Coverage = float64(res.HitPositive) / float64(positives)
	}
	if kind == "drop" && res.HitPositive > 0 {
		res.Warnings = append(res.Warnings, fmt.Sprintf("会误伤 %d 条用户标为重要/日报的消息", res.HitPositive))
	}
	if kind == "keep" && res.Hits > 0 && res.Precision < 0.3 {
		res.Warnings = append(res.Warnings, "命中里只有不到三成是用户标为重要的消息")
	}
	return res
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
