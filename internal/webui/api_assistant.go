package webui

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/watsonagenda/groupsentinel/internal/llm"
	"github.com/watsonagenda/groupsentinel/internal/store"
)

type assistantReq struct {
	Explanation string  `json:"explanation"`
	CardSeqs    []int64 `json:"card_seqs"`
}

// handleAssistantDraft 是「规则助理」：用户用自然语言把复杂判断讲清楚，
// 模型整理成至多 3 条规则提案。提案只以停用草稿落库，绝不自动生效。
func (s *Server) handleAssistantDraft(w http.ResponseWriter, r *http.Request) {
	if s.o.Cfg.LLM.Provider == "off" {
		writeErr(w, http.StatusBadRequest, "LLM 未启用（provider=off），助理不可用")
		return
	}
	var req assistantReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体需要是 JSON")
		return
	}
	explanation := truncateRunes(strings.TrimSpace(req.Explanation), 2000)
	if explanation == "" {
		writeErr(w, http.StatusBadRequest,
			"请先把你的判断讲清楚，例如「这类消息通常不重要，但出现『限量/秒杀』时例外」")
		return
	}
	idx, verdicts, labels := s.snapshotIndex()
	if len(req.CardSeqs) > 10 {
		req.CardSeqs = req.CardSeqs[:10]
	}
	cards := make([]llm.ConfirmedCard, 0, len(req.CardSeqs))
	for _, seq := range req.CardSeqs {
		rec, ok := idx[seq]
		if !ok {
			continue
		}
		imp, category, note := 0, "", ""
		if l, ok := labels[seq]; ok {
			imp = l.ResolvedImportance()
			category = l.Category
			note = l.Note
		}
		if imp == 0 {
			if v, ok := verdicts[seq]; ok {
				imp = v.Importance
			}
		}
		cards = append(cards, llm.ConfirmedCard{
			Seq: rec.Seq, Text: rec.Text,
			Group: rec.GroupName, Sender: rec.SenderName,
			Importance: imp, Category: category, Note: note,
		})
	}
	var existing []llm.RuleSummary
	for _, ru := range s.o.Store.RulesCurrent() {
		existing = append(existing, llm.RuleSummary{Kind: ru.Kind, Title: ru.Title, Description: ru.Description})
		if len(existing) >= 30 {
			break
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	out, err := s.o.Analyzer.DraftRules(ctx, llm.DraftRequest{
		Explanation: explanation,
		Cards:       cards,
		Existing:    existing,
		Profile:     s.o.Pipeline.Profile(),
	})
	if err != nil {
		code := http.StatusBadGateway
		if errors.Is(err, llm.ErrProviderOff) {
			code = http.StatusBadRequest
		}
		writeErr(w, code, "模型调用失败："+err.Error())
		return
	}
	saved := make([]store.RuleRecord, 0, len(out.Proposals))
	for i, p := range out.Proposals {
		if p.Invalid {
			continue // 服务端已知正则无效，不落库
		}
		rec := store.RuleRecord{
			ID:          fmt.Sprintf("r_as_%d_%d", time.Now().UnixNano(), i),
			Kind:        p.Kind,
			Pattern:     p.Pattern,
			Title:       p.Title,
			Description: p.Description,
			Condition:   p.Condition,
			Exception:   p.Exception,
			Scope:       p.Scope,
			Source:      "assistant",
			Disabled:    true, // 草稿一律停用
		}
		if err := s.o.Pipeline.AddRuleRecord(rec); err != nil {
			writeErr(w, http.StatusInternalServerError, "提案保存失败："+err.Error())
			return
		}
		saved = append(saved, rec)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"reply":      out.Reply,
		"proposals":  saved,
		"disclaimer": "助理只帮你整理筛选规则，不会发送任何消息。提案已保存为停用草稿，请到「机制」页逐条确认后启用。",
	})
}
