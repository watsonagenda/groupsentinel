package webui

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/watsonagenda/groupsentinel/internal/llm"
	"github.com/watsonagenda/groupsentinel/internal/store"
)

// ruleView 在规则记录上附加服务端校验结果（正则是否有效）。
type ruleView struct {
	store.RuleRecord
	Invalid bool `json:"invalid,omitempty"`
}

func ruleViews(recs []store.RuleRecord) []ruleView {
	out := make([]ruleView, 0, len(recs))
	for _, r := range recs {
		rv := ruleView{RuleRecord: r}
		if (r.Kind == "drop" || r.Kind == "keep") && r.Pattern != "" {
			if _, err := regexp.Compile(r.Pattern); err != nil {
				rv.Invalid = true
			}
		}
		out = append(out, rv)
	}
	return out
}

func (s *Server) handleRulesList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"rules": ruleViews(s.o.Store.RulesCurrent())})
}

type ruleReq struct {
	Kind        string   `json:"kind"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Condition   string   `json:"condition"`
	Exception   string   `json:"exception"`
	Pattern     string   `json:"pattern"`
	Scope       string   `json:"scope"`
	Examples    []string `json:"examples"`
	Disabled    *bool    `json:"disabled"`
}

func normalizeRuleReq(req *ruleReq) error {
	req.Kind = strings.ToLower(strings.TrimSpace(req.Kind))
	switch req.Kind {
	case "drop", "keep", "hint":
	default:
		return fmt.Errorf("规则类型只能是 drop / keep / hint")
	}
	req.Title = truncateRunes(strings.TrimSpace(req.Title), 30)
	req.Description = truncateRunes(strings.TrimSpace(req.Description), 300)
	req.Condition = truncateRunes(strings.TrimSpace(req.Condition), 200)
	req.Exception = truncateRunes(strings.TrimSpace(req.Exception), 200)
	req.Pattern = truncateRunes(strings.TrimSpace(req.Pattern), 200)
	req.Scope = truncateRunes(strings.TrimSpace(req.Scope), 100)
	if req.Scope == "" {
		req.Scope = "*"
	}
	if req.Kind == "drop" || req.Kind == "keep" {
		if req.Pattern == "" {
			return fmt.Errorf("drop / keep 规则必须提供正则")
		}
		if _, err := regexp.Compile(req.Pattern); err != nil {
			return fmt.Errorf("正则无效：%v", err)
		}
	} else {
		req.Pattern = ""
		if req.Title == "" && req.Description == "" && req.Condition == "" {
			return fmt.Errorf("提示规则至少要写标题、描述或条件")
		}
	}
	return nil
}

func (s *Server) handleRuleCreate(w http.ResponseWriter, r *http.Request) {
	var req ruleReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体需要是 JSON")
		return
	}
	if err := normalizeRuleReq(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	rec := store.RuleRecord{
		ID:          fmt.Sprintf("r_w_%d", time.Now().UnixNano()),
		Kind:        req.Kind,
		Pattern:     req.Pattern,
		Title:       req.Title,
		Description: req.Description,
		Condition:   req.Condition,
		Exception:   req.Exception,
		Scope:       req.Scope,
		Source:      "webui",
		Examples:    req.Examples,
	}
	if req.Disabled != nil {
		rec.Disabled = *req.Disabled
	}
	if err := s.o.Pipeline.AddRuleRecord(rec); err != nil {
		writeErr(w, http.StatusInternalServerError, "规则保存失败："+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rule": ruleView{RuleRecord: rec}})
}

type ruleUpdateReq struct {
	Title       *string `json:"title"`
	Description *string `json:"description"`
	Condition   *string `json:"condition"`
	Exception   *string `json:"exception"`
	Pattern     *string `json:"pattern"`
	Scope       *string `json:"scope"`
	Disabled    *bool   `json:"disabled"`
}

func (s *Server) handleRuleUpdate(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var found store.RuleRecord
	ok := false
	for _, ru := range s.o.Store.RulesCurrent() {
		if ru.ID == id {
			found, ok = ru, true
			break
		}
	}
	if !ok {
		writeErr(w, http.StatusNotFound, "规则不存在")
		return
	}
	var req ruleUpdateReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体需要是 JSON")
		return
	}
	if req.Title != nil {
		found.Title = truncateRunes(strings.TrimSpace(*req.Title), 30)
	}
	if req.Description != nil {
		found.Description = truncateRunes(strings.TrimSpace(*req.Description), 300)
	}
	if req.Condition != nil {
		found.Condition = truncateRunes(strings.TrimSpace(*req.Condition), 200)
	}
	if req.Exception != nil {
		found.Exception = truncateRunes(strings.TrimSpace(*req.Exception), 200)
	}
	if req.Scope != nil {
		found.Scope = truncateRunes(strings.TrimSpace(*req.Scope), 100)
	}
	if req.Pattern != nil {
		found.Pattern = truncateRunes(strings.TrimSpace(*req.Pattern), 200)
	}
	if req.Disabled != nil {
		found.Disabled = *req.Disabled
	}
	if found.Kind == "drop" || found.Kind == "keep" {
		if found.Pattern == "" {
			writeErr(w, http.StatusBadRequest, "drop / keep 规则必须提供正则")
			return
		}
		if _, err := regexp.Compile(found.Pattern); err != nil {
			writeErr(w, http.StatusBadRequest, "正则无效："+err.Error())
			return
		}
	}
	found.TS = 0 // 交给 store 打新时间
	if err := s.o.Pipeline.AddRuleRecord(found); err != nil {
		writeErr(w, http.StatusInternalServerError, "规则保存失败："+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rule": ruleView{RuleRecord: found}})
}

func (s *Server) handleRuleDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ok := false
	for _, ru := range s.o.Store.RulesCurrent() {
		if ru.ID == id {
			ok = true
			break
		}
	}
	if !ok {
		writeErr(w, http.StatusNotFound, "规则不存在")
		return
	}
	rec := store.RuleRecord{ID: id, Deleted: true, Source: "webui"}
	if err := s.o.Pipeline.AddRuleRecord(rec); err != nil {
		writeErr(w, http.StatusInternalServerError, "规则删除失败："+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

type replayReq struct {
	RuleIDs     []string        `json:"rule_ids"`
	Drafts      []llm.RuleDraft `json:"drafts"`
	SampleLimit int             `json:"sample_limit"`
}

func (s *Server) handleRulesReplay(w http.ResponseWriter, r *http.Request) {
	var req replayReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体需要是 JSON")
		return
	}
	results := s.o.Analyze.Replay(req.RuleIDs, req.Drafts, req.SampleLimit)
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}
