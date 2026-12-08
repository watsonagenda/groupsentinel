package webui

import (
	"errors"
	"net/http"

	"github.com/watsonagenda/groupsentinel/internal/analyze"
	"github.com/watsonagenda/groupsentinel/internal/llm"
	"github.com/watsonagenda/groupsentinel/internal/store"
)

type analysisSummary struct {
	ID         string `json:"id"`
	CreatedAt  int64  `json:"created_at"`
	Accepted   bool   `json:"accepted"`
	InputCount int    `json:"input_count"`
	RuleCount  int    `json:"rule_count"`
	HasProfile bool   `json:"has_profile"`
	SessionID  string `json:"session_id,omitempty"`
}

func summarize(a store.AnalysisRecord) analysisSummary {
	return analysisSummary{
		ID:         a.ID,
		CreatedAt:  a.CreatedAt,
		Accepted:   a.Accepted,
		InputCount: a.InputCount,
		RuleCount:  len(a.Rules),
		HasProfile: a.Profile != "",
		SessionID:  a.SessionID,
	}
}

func (s *Server) handleAnalysisStatus(w http.ResponseWriter, r *http.Request) {
	var job any
	if j, ok := s.o.Analyze.Job(); ok {
		job = j
	}
	var latest *analysisSummary
	if rec, ok, _ := s.o.Store.LatestAnalysis(); ok {
		sum := summarize(rec)
		latest = &sum
	}
	writeJSON(w, http.StatusOK, map[string]any{"job": job, "latest": latest})
}

type analysisStartReq struct {
	SessionID string `json:"session_id"`
}

func (s *Server) handleAnalysisStart(w http.ResponseWriter, r *http.Request) {
	if s.o.Cfg.LLM.Provider == "off" {
		writeErr(w, http.StatusBadRequest, "LLM 未启用（provider=off），无法分析")
		return
	}
	var req analysisStartReq
	if err := decodeJSON(w, r, &req); err != nil {
		req = analysisStartReq{}
	}
	job, err := s.o.Analyze.StartAnalyze(req.SessionID)
	if err != nil {
		switch {
		case errors.Is(err, analyze.ErrRunning):
			writeErr(w, http.StatusConflict, err.Error())
		case errors.Is(err, analyze.ErrInsufficient):
			writeErr(w, http.StatusBadRequest, err.Error())
		default:
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	if req.SessionID != "" {
		if ts, ok := s.o.Train.Session(); ok && ts.ID == req.SessionID && ts.Status == "reviewing" {
			_ = s.o.Train.MarkAnalyzing()
		}
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"job": job, "train": s.trainView()})
}

func (s *Server) handleAnalysisLatest(w http.ResponseWriter, r *http.Request) {
	rec, ok, err := s.o.Store.LatestAnalysis()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !ok {
		writeErr(w, http.StatusNotFound, "还没有分析结果")
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) handleAnalysisGet(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rec, ok, err := s.o.Store.AnalysisByID(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !ok {
		writeErr(w, http.StatusNotFound, "分析记录不存在")
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

type analysisAcceptReq struct {
	ApplyProfile bool  `json:"apply_profile"`
	RuleIdxs     []int `json:"rule_idxs"`
	Enable       bool  `json:"enable"`
	SessionID    string `json:"session_id"`
}

func (s *Server) handleAnalysisAccept(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req analysisAcceptReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体需要是 JSON")
		return
	}
	rec, hasRec, _ := s.o.Store.AnalysisByID(id)
	res, err := s.o.Analyze.Accept(id, req.ApplyProfile, req.RuleIdxs, req.Enable)
	if err != nil {
		switch {
		case errors.Is(err, analyze.ErrAccepted):
			writeErr(w, http.StatusConflict, err.Error())
		case errors.Is(err, analyze.ErrNotFound):
			writeErr(w, http.StatusNotFound, err.Error())
		default:
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	if res.ProfileSaved {
		s.o.Pipeline.SetProfile(res.Profile)
	}
	if len(res.RulesCreated) > 0 {
		if err := s.o.Pipeline.ReloadDynamicRules(); err != nil {
			writeErr(w, http.StatusInternalServerError, "规则已保存但热应用失败："+err.Error())
			return
		}
	}
	if hasRec && len(rec.Examples) > 0 {
		ex := make([]llm.Example, 0, len(rec.Examples))
		for _, e := range rec.Examples {
			ex = append(ex, llm.Example{Text: e.Text, Label: e.Label, Note: e.Note})
		}
		s.o.Pipeline.SetAnalysisExamples(ex)
	}
	sessionID := req.SessionID
	if sessionID == "" && hasRec {
		sessionID = rec.SessionID
	}
	if sessionID != "" {
		if ts, ok := s.o.Train.Session(); ok && ts.ID == sessionID && ts.Status == "analyzing" {
			_ = s.o.Train.MarkDone()
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"profile_saved": res.ProfileSaved,
		"rules_created": res.RulesCreated,
		"train":         s.trainView(),
	})
}
