package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/watsonagenda/groupsentinel/internal/config"
	"github.com/watsonagenda/groupsentinel/internal/llm"
	"github.com/watsonagenda/groupsentinel/internal/pipeline"
	"github.com/watsonagenda/groupsentinel/internal/rules"
	"github.com/watsonagenda/groupsentinel/internal/sink"
	"github.com/watsonagenda/groupsentinel/internal/store"
)

func newProfileServer(t *testing.T) (*Server, *pipeline.Pipeline, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	engine, err := rules.New([]string{"g1"}, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		LLM: config.LLM{Batch: config.Batch{MaxSize: 10, MaxWaitSeconds: 30}, MaxExamples: 8},
		Storage: config.Storage{Path: dir},
	}
	pl := pipeline.New(cfg, st, engine, llm.Off{}, &sink.Sink{})
	return &Server{o: Options{Store: st, Pipeline: pl}}, pl, st
}

func profileRequest(t *testing.T, s *Server, method, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "/api/v1/profile", strings.NewReader(body))
	if method != http.MethodDelete {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	if method == http.MethodPut {
		s.handleProfilePut(rec, req)
	} else {
		s.handleProfileDelete(rec, req)
	}
	return rec
}

func TestProfileAPISaveAndDelete(t *testing.T) {
	s, pl, st := newProfileServer(t)

	rec := profileRequest(t, s, http.MethodPut, `{"profile":" 只关心截止与限时优惠 "}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("保存画像应成功：%d %s", rec.Code, rec.Body.String())
	}
	if got := pl.Profile(); got != "只关心截止与限时优惠" {
		t.Fatalf("保存后判定器应使用新画像：%q", got)
	}
	if got, ok, _ := st.LoadProfile(); !ok || got != "只关心截止与限时优惠" {
		t.Fatalf("保存后 profile.md 应更新：%v %q", ok, got)
	}

	rec = profileRequest(t, s, http.MethodDelete, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("清空画像应成功：%d %s", rec.Code, rec.Body.String())
	}
	if _, ok, _ := st.LoadProfile(); ok {
		t.Fatal("清空后 profile.md 不应存在")
	}
	if got := pl.Profile(); got != "" {
		t.Fatalf("清空后生成画像不应继续生效：%q", got)
	}
}

func TestProfileAPIRejectsTooLong(t *testing.T) {
	s, _, _ := newProfileServer(t)
	long := strings.Repeat("画", 5001)
	rec := profileRequest(t, s, http.MethodPut, `{"profile":"`+long+`"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("超长画像应拒绝：%d %s", rec.Code, rec.Body.String())
	}
}

func TestProfileAPIRejectsInvalidJSON(t *testing.T) {
	s, _, _ := newProfileServer(t)
	rec := profileRequest(t, s, http.MethodPut, `{"profile":}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非法 JSON 应拒绝：%d %s", rec.Code, rec.Body.String())
	}
}
