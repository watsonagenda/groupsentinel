package webui

import (
	"net/http"
	"strings"
	"unicode/utf8"
)

const maxProfileRunes = 5000

type profilePutReq struct {
	Profile string `json:"profile"`
}

func (s *Server) handleProfilePut(w http.ResponseWriter, r *http.Request) {
	var req profilePutReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体需要是 JSON：{\"profile\":\"…\"}")
		return
	}
	profile := strings.TrimSpace(req.Profile)
	if utf8.RuneCountInString(profile) > maxProfileRunes {
		writeErr(w, http.StatusBadRequest, "画像过长：最多 5000 字符")
		return
	}
	if profile == "" {
		s.clearProfile(w)
		return
	}
	if err := s.o.Store.SaveProfile(profile); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.o.Pipeline.SetProfile(profile)
	writeJSON(w, http.StatusOK, map[string]any{"profile": profile})
}

func (s *Server) handleProfileDelete(w http.ResponseWriter, r *http.Request) {
	s.clearProfile(w)
}

func (s *Server) clearProfile(w http.ResponseWriter) {
	if err := s.o.Store.DeleteProfile(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.o.Pipeline.SetProfile("")
	writeJSON(w, http.StatusOK, map[string]any{"profile": s.o.Pipeline.Profile()})
}
