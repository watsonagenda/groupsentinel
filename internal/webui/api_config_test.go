package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/watsonagenda/groupsentinel/internal/config"
)

func newConfigAPIServer(t *testing.T) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	body := `rules:
  group_allowlist: ["100200300"]
sink:
  group_id: "100200301"
  dry_run: true
source:
  host: 127.0.0.1
  port: 8091
  access_token: "REPLACE_WITH_ACCESS_TOKEN"
llm:
  provider: off
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return &Server{o: Options{CfgPath: path, Cfg: cfg}}, path
}

func postConfigBody(t *testing.T, s *Server, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/config", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.handleConfigPost(rec, req)
	return rec
}

func decodeResponseMap(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("响应不是 JSON：%v\n%s", err, rec.Body.String())
	}
	return got
}

func TestConfigPostPersistsWriteOnlySecretsAndModel(t *testing.T) {
	s, path := newConfigAPIServer(t)
	const sourceToken = "source-token-sentinel"
	const apiKey = "llm-key-sentinel"
	body := `{
		"allow_groups":["100200300"],
		"sink_group":"100200301",
		"source_access_token":"` + sourceToken + `",
		"llm_provider":"openai_compatible",
		"llm_base_url":"http://127.0.0.1:3425/v1",
		"llm_api_key":"` + apiKey + `",
		"llm_model":"magpie-local"
	}`
	rec := postConfigBody(t, s, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("保存完整向导配置应成功：%d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), sourceToken) || strings.Contains(rec.Body.String(), apiKey) {
		t.Fatalf("响应不得回显密钥：%s", rec.Body.String())
	}

	resp := decodeResponseMap(t, rec)
	cfgView, _ := resp["config"].(map[string]any)
	if cfgView["source_has_access_token"] != true {
		t.Fatalf("config 响应应显示协议端令牌已配置：%#v", cfgView)
	}
	llm, _ := cfgView["llm"].(map[string]any)
	if llm["provider"] != "openai_compatible" || llm["model"] != "magpie-local" || llm["has_key"] != true {
		t.Fatalf("config 响应中的模型状态不对：%#v", llm)
	}

	merged, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if merged.Source.AccessToken != sourceToken {
		t.Fatalf("协议端令牌未写入合并配置：%q", merged.Source.AccessToken)
	}
	if merged.LLM.Provider != "openai_compatible" || merged.LLM.APIKey != apiKey ||
		merged.LLM.BaseURL != "http://127.0.0.1:3425/v1" || merged.LLM.Model != "magpie-local" {
		t.Fatalf("模型配置未完整写入：%+v", merged.LLM)
	}

	raw, err := os.ReadFile(config.OverridesPathFor(path))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), sourceToken) || !strings.Contains(string(raw), apiKey) {
		t.Fatalf("write-only 密钥应只落入覆盖层文件：%s", raw)
	}
}

func TestConfigPostUpdatesOnlyProvidedLLMField(t *testing.T) {
	s, path := newConfigAPIServer(t)
	provider := "openai_compatible"
	baseURL := "https://api.example.com/v1"
	apiKey := "existing-key"
	model := "existing-model"
	if _, err := config.SaveOverrides(path, &config.Overrides{LLM: &config.LLMOverride{
		Provider: &provider,
		BaseURL:  &baseURL,
		APIKey:   &apiKey,
		Model:    &model,
	}}); err != nil {
		t.Fatal(err)
	}

	rec := postConfigBody(t, s, `{"llm_model":"new-model"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("只更新模型名应成功：%d %s", rec.Code, rec.Body.String())
	}
	merged, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if merged.LLM.Model != "new-model" || merged.LLM.BaseURL != baseURL ||
		merged.LLM.APIKey != apiKey || merged.LLM.Provider != provider {
		t.Fatalf("部分更新不得覆盖其它 LLM 字段：%+v", merged.LLM)
	}
}

func TestConfigPostBlankAPIKeyPreservesExistingSecret(t *testing.T) {
	s, path := newConfigAPIServer(t)
	provider := "openai_compatible"
	baseURL := "https://api.example.com/v1"
	apiKey := "existing-key"
	model := "existing-model"
	if _, err := config.SaveOverrides(path, &config.Overrides{LLM: &config.LLMOverride{
		Provider: &provider,
		BaseURL:  &baseURL,
		APIKey:   &apiKey,
		Model:    &model,
	}}); err != nil {
		t.Fatal(err)
	}

	rec := postConfigBody(t, s, `{"llm_api_key":"   ","llm_model":"new-model"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("空白 API Key 应作为保留旧值处理：%d %s", rec.Code, rec.Body.String())
	}
	merged, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if merged.LLM.APIKey != apiKey || merged.LLM.Model != "new-model" {
		t.Fatalf("空白 key 不得擦除旧密钥：%+v", merged.LLM)
	}
}

func TestConfigPostRejectsInvalidLLMBaseURLWithoutChangingOverrides(t *testing.T) {
	s, path := newConfigAPIServer(t)
	provider := "openai_compatible"
	baseURL := "https://api.example.com/v1"
	apiKey := "existing-key"
	model := "existing-model"
	if _, err := config.SaveOverrides(path, &config.Overrides{LLM: &config.LLMOverride{
		Provider: &provider,
		BaseURL:  &baseURL,
		APIKey:   &apiKey,
		Model:    &model,
	}}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(config.OverridesPathFor(path))
	if err != nil {
		t.Fatal(err)
	}

	const secret = "{{SECRET_1l93huzq}}"
	rec := postConfigBody(t, s, `{"llm_base_url":"https://user:`+secret+`@example.com/v1?key=`+secret+`"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非法 Base URL 应拒绝：%d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), secret) {
		t.Fatalf("校验错误不得回显 URL 中的敏感内容：%s", rec.Body.String())
	}
	after, err := os.ReadFile(config.OverridesPathFor(path))
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatal("校验失败不得改动已有覆盖层")
	}
}

func TestConfigViewExposesSecretPresenceButNotValues(t *testing.T) {
	cfg := &config.Config{
		Rules:  config.Rules{GroupAllowlist: []string{"100200300"}},
		Sink:   config.Sink{GroupID: "100200301", DryRun: true},
		Source: config.Source{AccessToken: "{{SECRET_pb5fz6rh}}"},
		LLM: config.LLM{
			Provider: "openai_compatible",
			BaseURL:  "https://api.example.com/v1",
			APIKey:   "{{SECRET_b15qy5to}}",
			Model:    "model-a",
		},
	}
	raw, err := json.Marshal(configViewOf(cfg, "/tmp/config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if strings.Contains(text, "{{SECRET_pb5fz6rh}}") || strings.Contains(text, "{{SECRET_b15qy5to}}") {
		t.Fatalf("配置视图不得回显实际密钥：%s", text)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got["source_has_access_token"] != true {
		t.Fatalf("应只暴露协议端令牌是否已配置：%s", text)
	}
	llm, _ := got["llm"].(map[string]any)
	if llm["has_key"] != true {
		t.Fatalf("应只暴露模型密钥是否已配置：%s", text)
	}
}

func TestConfigViewDoesNotTreatTemplateTokenAsConfigured(t *testing.T) {
	cfg := &config.Config{Source: config.Source{AccessToken: config.AccessTokenPlaceholder}}
	if configViewOf(cfg, "/tmp/config.yaml").SourceHasAccessToken {
		t.Fatal("模板占位令牌不能显示为已配置")
	}
}

func TestConfigViewDoesNotTreatBlankLLMKeyAsConfigured(t *testing.T) {
	cfg := &config.Config{LLM: config.LLM{APIKey: " \t\n "}}
	if configViewOf(cfg, "/tmp/config.yaml").LLM.HasKey {
		t.Fatal("空白模型密钥不能显示为已配置")
	}
}

func TestConfigPostRejectsTemplateSourceToken(t *testing.T) {
	s, path := newConfigAPIServer(t)
	for _, token := range []string{
		"REPLACE_WITH_ACCESS_TOKEN",
		"replace_with_access_token",
		"Replace_With_Access_Token",
	} {
		rec := postConfigBody(t, s, `{"source_access_token":"`+token+`"}`)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("模板占位令牌 %q 应拒绝：%d %s", token, rec.Code, rec.Body.String())
		}
		if _, err := os.Stat(config.OverridesPathFor(path)); !os.IsNotExist(err) {
			t.Fatalf("拒绝请求不得写入覆盖层：%v", err)
		}
	}
}
