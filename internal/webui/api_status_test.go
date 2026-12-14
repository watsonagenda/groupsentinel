package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/watsonagenda/groupsentinel/internal/config"
	"github.com/watsonagenda/groupsentinel/internal/llm"
	"github.com/watsonagenda/groupsentinel/internal/pipeline"
	"github.com/watsonagenda/groupsentinel/internal/rules"
	"github.com/watsonagenda/groupsentinel/internal/sink"
	"github.com/watsonagenda/groupsentinel/internal/store"
	"github.com/watsonagenda/groupsentinel/internal/train"
)

func TestStatusDoesNotTreatBlankLLMKeyAsConfigured(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	cfg := &config.Config{
		Rules: config.Rules{GroupAllowlist: []string{"group-1"}},
		Sink:  config.Sink{GroupID: "target-group", DryRun: true},
		LLM: config.LLM{
			Provider: "openai_compatible",
			BaseURL:  "https://api.example.com/v1",
			APIKey:   " \t\n ",
			Model:    "test-model",
		},
		WebUI: config.WebUI{Host: "127.0.0.1", Port: 8092},
	}
	engine, err := rules.New(cfg.Rules.GroupAllowlist, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{o: Options{
		Cfg:       cfg,
		Store:     st,
		Pipeline:  pipeline.New(cfg, st, engine, llm.Off{}, &sink.Sink{}),
		Train:     train.NewManager(st, cfg.Train),
		StartedAt: time.Now(),
	}}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/status", nil)
	rec := httptest.NewRecorder()
	s.handleStatus(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status 应成功：%d %s", rec.Code, rec.Body.String())
	}
	var got struct {
		LLMHasKey bool `json:"llm_has_key"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.LLMHasKey {
		t.Fatal("空白模型密钥不能显示为已配置")
	}
}
