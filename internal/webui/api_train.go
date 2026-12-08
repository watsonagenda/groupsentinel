package webui

import (
	"errors"
	"net/http"

	"github.com/watsonagenda/groupsentinel/internal/train"
)

type trainStartReq struct {
	TargetCount int `json:"target_count"`
	TargetHours int `json:"target_hours"`
}

func (s *Server) handleTrainGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.trainView())
}

func (s *Server) handleTrainStart(w http.ResponseWriter, r *http.Request) {
	if !s.o.Cfg.Sink.DryRun {
		writeErr(w, http.StatusBadRequest,
			"开始采样前请先在「设置」中开启演练模式：训练期间判定一律不转发，演练模式让这条保证肉眼可见。")
		return
	}
	if s.o.Cfg.LLM.Provider == "off" {
		writeErr(w, http.StatusBadRequest,
			"LLM 未启用（provider=off），采样样本会全部停在「拿不准」。请先配置模型。")
		return
	}
	var req trainStartReq
	if err := decodeJSON(w, r, &req); err != nil {
		// 空请求体用默认参数
		req = trainStartReq{}
	}
	ts, err := s.o.Train.Start(req.TargetCount, req.TargetHours)
	if err != nil {
		if errors.Is(err, train.ErrAlreadyActive) {
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "train": s.trainView()})
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"session": ts, "collected": 0})
}

func (s *Server) handleTrainStop(w http.ResponseWriter, r *http.Request) {
	ts, err := s.o.Train.Stop()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"session": ts, "collected": s.o.Train.Collected()})
}

func (s *Server) handleTrainAbandon(w http.ResponseWriter, r *http.Request) {
	ts, err := s.o.Train.Abandon()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"session": ts})
}
