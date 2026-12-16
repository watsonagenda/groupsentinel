package webui

import (
	"context"
	"crypto/sha256"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/watsonagenda/groupsentinel/internal/config"
	"github.com/watsonagenda/groupsentinel/internal/store"
)

// trainView 是训练会话与其收集进度的展示视图。
type trainView struct {
	Session   *store.TrainSession `json:"session,omitempty"`
	Collected int                 `json:"collected"`
}

type statusResp struct {
	Version              string         `json:"version"`
	UptimeSeconds        int64          `json:"uptime_seconds"`
	SourceConnected      bool           `json:"source_connected"`
	SourceHasAccessToken bool           `json:"source_has_access_token"`
	Dropped              int64          `json:"dropped"`
	DryRun               bool           `json:"dry_run"`
	SinkGroup            string         `json:"sink_group"`
	Groups               []string       `json:"groups"`
	Counts               map[string]int `json:"counts"`
	Pending              int            `json:"pending"`
	Profile              string         `json:"profile,omitempty"`
	Train                trainView      `json:"train"`
	LLMProvider          string         `json:"llm_provider"`
	LLMBaseURL           string         `json:"llm_base_url"`
	LLMModel             string         `json:"llm_model,omitempty"`
	LLMHasKey            bool           `json:"llm_has_key"`
	WebUIHost            string         `json:"webui_host"`
	WebUIPort            int            `json:"webui_port"`
	App                  any            `json:"app,omitempty"` // 「一个软件」模式的伴随进程状态
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	cfg := s.o.Cfg
	allow := s.allowSet()
	since := time.Now().Add(-24 * time.Hour).Unix()
	records, verdicts := s.o.Store.Snapshot()
	labels := s.o.Store.LatestLabels()
	counts := map[string]int{"total": 0, "immediate": 0, "digest": 0, "ignored": 0}
	pending := 0
	for _, rec := range records {
		// 顶栏计数同样只认白名单群：群被移出后，遗留记录不能让
		// 「待定 N」出现点不开的幽灵计数，24h 统计也要和看板口径一致。
		if !allow[rec.GroupID] {
			continue
		}
		if rec.TS >= since {
			if v := verdicts[rec.Seq]; v.Mode != "train" {
				counts["total"]++
				switch {
				case v.Importance >= 3:
					counts["immediate"]++
				case v.Importance == 2:
					counts["digest"]++
				default:
					counts["ignored"]++
				}
			}
		}
		v, hasV := verdicts[rec.Seq]
		if !hasV || !v.Uncertain || v.Mode == "train" {
			continue
		}
		if _, hasL := labels[rec.Seq]; hasL {
			continue
		}
		pending++
	}
	var connected bool
	var dropped int64
	if s.o.Connected != nil {
		connected = s.o.Connected()
	}
	if s.o.Dropped != nil {
		dropped = s.o.Dropped()
	}
	writeJSON(w, http.StatusOK, statusResp{
		Version:              s.o.Version,
		UptimeSeconds:        int64(time.Since(s.o.StartedAt).Seconds()),
		SourceConnected:      connected,
		SourceHasAccessToken: config.AccessTokenConfigured(cfg.Source.AccessToken),
		Dropped:              dropped,
		DryRun:               cfg.Sink.DryRun,
		SinkGroup:            cfg.Sink.GroupID,
		Groups:               cfg.Rules.GroupAllowlist,
		Counts:               counts,
		Pending:              pending,
		Profile:              s.o.Pipeline.Profile(),
		Train:                s.trainView(),
		LLMProvider:          cfg.LLM.Provider,
		LLMBaseURL:           cfg.LLM.BaseURL,
		LLMModel:             cfg.LLM.Model,
		LLMHasKey:            config.LLMKeyConfigured(cfg.LLM.APIKey),
		WebUIHost:            cfg.WebUI.Host,
		WebUIPort:            cfg.WebUI.Port,
		App:                  appStatus(s.o.AppStatus),
	})
}

// appStatus 安全地取伴随进程状态（未启用 app 模式时返回 nil，字段省略）。
func appStatus(f func() any) any {
	if f == nil {
		return nil
	}
	return f()
}

func (s *Server) trainView() trainView {
	ts, ok := s.o.Train.Session()
	if !ok {
		return trainView{}
	}
	return trainView{Session: &ts, Collected: s.o.Train.Collected()}
}

// ---------- 配置 ----------

type configView struct {
	AllowGroups          []string     `json:"allow_groups"`
	SinkGroup            string       `json:"sink_group"`
	DryRun               bool         `json:"dry_run"`
	MaxPerHour           int          `json:"max_per_hour"`
	DailyCap             int          `json:"daily_cap"`
	SourceHost           string       `json:"source_host"`
	SourcePort           int          `json:"source_port"`
	SourceHasAccessToken bool         `json:"source_has_access_token"`
	LLM                  llmView      `json:"llm"`
	Train                config.Train `json:"train"`
	WebUIHost            string       `json:"webui_host"`
	WebUIPort            int          `json:"webui_port"`
	WebUIAllowRemote     bool         `json:"webui_allow_remote"`
	OverridesPath        string       `json:"overrides_path"`
}

type llmView struct {
	Provider        string `json:"provider"`
	BaseURL         string `json:"base_url"`
	Model           string `json:"model"`
	HasKey          bool   `json:"has_key"`
	InterestProfile string `json:"interest_profile"`
}

func configViewOf(cfg *config.Config, cfgPath string) configView {
	return configView{
		AllowGroups:          append([]string(nil), cfg.Rules.GroupAllowlist...),
		SinkGroup:            cfg.Sink.GroupID,
		DryRun:               cfg.Sink.DryRun,
		MaxPerHour:           cfg.Sink.MaxPerHour,
		DailyCap:             cfg.Sink.DailyCap,
		SourceHost:           cfg.Source.Host,
		SourcePort:           cfg.Source.Port,
		SourceHasAccessToken: config.AccessTokenConfigured(cfg.Source.AccessToken),
		LLM: llmView{
			Provider:        cfg.LLM.Provider,
			BaseURL:         cfg.LLM.BaseURL,
			Model:           cfg.LLM.Model,
			HasKey:          config.LLMKeyConfigured(cfg.LLM.APIKey),
			InterestProfile: cfg.LLM.InterestProfile,
		},
		Train:            cfg.Train,
		WebUIHost:        cfg.WebUI.Host,
		WebUIPort:        cfg.WebUI.Port,
		WebUIAllowRemote: cfg.WebUI.AllowRemote,
		OverridesPath:    config.OverridesPathFor(cfgPath),
	}
}

func (s *Server) handleConfigGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, configViewOf(s.o.Cfg, s.o.CfgPath))
}

type configPostReq struct {
	AllowGroups          []string `json:"allow_groups"`
	SinkGroup            string   `json:"sink_group"`
	DryRun               *bool    `json:"dry_run"`
	ConfirmSinkChange    bool     `json:"confirm_sink_change"`
	ConfirmDisableDryRun bool     `json:"confirm_disable_dry_run"`
	MaxPerHour           *int     `json:"max_per_hour"`
	DailyCap             *int     `json:"daily_cap"`
	TrainTargetCount     *int     `json:"train_target_count"`
	TrainTargetHours     *int     `json:"train_target_hours"`
	TrainMinConfirmed    *int     `json:"train_min_confirmed"`
	TrainMaxCount        *int     `json:"train_max_count"`
	SourceAccessToken    *string  `json:"source_access_token"`
	LLMProvider          *string  `json:"llm_provider"`
	LLMBaseURL           *string  `json:"llm_base_url"`
	LLMAPIKey            *string  `json:"llm_api_key"`
	LLMModel             *string  `json:"llm_model"`
}

func groupIDValid(id string) bool {
	if len(id) < 4 || len(id) > 12 {
		return false
	}
	for _, c := range id {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func ensureRules(ov *config.Overrides) *config.RulesOverride {
	if ov.Rules == nil {
		ov.Rules = &config.RulesOverride{}
	}
	return ov.Rules
}

func ensureSink(ov *config.Overrides) *config.SinkOverride {
	if ov.Sink == nil {
		ov.Sink = &config.SinkOverride{}
	}
	return ov.Sink
}

func ensureTrain(ov *config.Overrides) *config.TrainOverride {
	if ov.Train == nil {
		ov.Train = &config.TrainOverride{}
	}
	return ov.Train
}

func ensureSource(ov *config.Overrides) *config.SourceOverride {
	if ov.Source == nil {
		ov.Source = &config.SourceOverride{}
	}
	return ov.Source
}

func ensureLLM(ov *config.Overrides) *config.LLMOverride {
	if ov.LLM == nil {
		ov.LLM = &config.LLMOverride{}
	}
	return ov.LLM
}

func (s *Server) handleConfigPost(w http.ResponseWriter, r *http.Request) {
	var req configPostReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体需要是 JSON")
		return
	}
	ov, err := config.LoadOverrides(s.o.CfgPath)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取配置覆盖层失败："+err.Error())
		return
	}
	var notice []string

	if req.AllowGroups != nil {
		seen := make(map[string]bool, len(req.AllowGroups))
		clean := make([]string, 0, len(req.AllowGroups))
		for _, id := range req.AllowGroups {
			id = strings.TrimSpace(id)
			if id == "" || seen[id] {
				continue
			}
			if !groupIDValid(id) {
				writeErr(w, http.StatusBadRequest, "群号必须是 4–12 位数字："+id)
				return
			}
			seen[id] = true
			clean = append(clean, id)
		}
		ensureRules(ov).GroupAllowlist = &clean
		if len(clean) == 0 {
			notice = append(notice, "监控群列表为空：保存后不会监控任何群。")
		}
	}

	sinkChanged := false
	if req.SinkGroup != "" && req.SinkGroup != s.o.Cfg.Sink.GroupID {
		if !groupIDValid(req.SinkGroup) {
			writeErr(w, http.StatusBadRequest, "目标群号必须是 4–12 位数字")
			return
		}
		if !req.ConfirmSinkChange {
			writeJSON(w, http.StatusBadRequest, map[string]string{
				"error": "更换唯一目标群需要二次确认",
				"code":  "confirm_sink_change",
			})
			return
		}
		sink := ensureSink(ov)
		sink.GroupID = &req.SinkGroup
		forceDry := true
		sink.DryRun = &forceDry // 换目标群后强制回到演练模式
		sinkChanged = true
		notice = append(notice, "目标群已更换：已自动切回演练模式（dry_run=true）；确认新目标群无误后再关闭演练。")
	}

	if req.DryRun != nil && !sinkChanged {
		if !*req.DryRun && s.o.Cfg.Sink.DryRun && !req.ConfirmDisableDryRun {
			writeJSON(w, http.StatusBadRequest, map[string]string{
				"error": "关闭演练模式后，判定为「立刻转发」的消息会真实发到目标群，需要二次确认",
				"code":  "confirm_disable_dry_run",
			})
			return
		}
		ensureSink(ov).DryRun = req.DryRun
	}
	if req.MaxPerHour != nil {
		if *req.MaxPerHour < 1 || *req.MaxPerHour > 1000 {
			writeErr(w, http.StatusBadRequest, "每小时上限需在 1–1000 之间")
			return
		}
		ensureSink(ov).MaxPerHour = req.MaxPerHour
	}
	if req.DailyCap != nil {
		if *req.DailyCap < 1 || *req.DailyCap > 5000 {
			writeErr(w, http.StatusBadRequest, "每日上限需在 1–5000 之间")
			return
		}
		ensureSink(ov).DailyCap = req.DailyCap
	}

	if req.SourceAccessToken != nil {
		token := strings.TrimSpace(*req.SourceAccessToken)
		if token != "" {
			if config.IsAccessTokenPlaceholder(token) {
				writeErr(w, http.StatusBadRequest, "消息收发端访问令牌仍是模板占位符，请替换为真实令牌")
				return
			}
			if len(token) < 8 || len(token) > 256 || strings.ContainsAny(token, " \t\r\n") {
				writeErr(w, http.StatusBadRequest, "消息收发端访问令牌需为 8–256 个非空白字符")
				return
			}
			ensureSource(ov).AccessToken = &token
		}
	}

	if req.LLMProvider != nil {
		provider := strings.TrimSpace(*req.LLMProvider)
		if provider != "off" && provider != "openai_compatible" {
			writeErr(w, http.StatusBadRequest, "模型 provider 只能是 openai_compatible 或 off")
			return
		}
		ensureLLM(ov).Provider = &provider
	}
	if req.LLMBaseURL != nil {
		baseURL := strings.TrimSpace(*req.LLMBaseURL)
		if baseURL == "" {
			writeErr(w, http.StatusBadRequest, "模型 Base URL 不能为空")
			return
		}
		ensureLLM(ov).BaseURL = &baseURL
	}
	if req.LLMAPIKey != nil {
		apiKey := strings.TrimSpace(*req.LLMAPIKey)
		if apiKey != "" {
			ensureLLM(ov).APIKey = &apiKey
		}
	}
	if req.LLMModel != nil {
		model := strings.TrimSpace(*req.LLMModel)
		if model == "" {
			writeErr(w, http.StatusBadRequest, "模型名称不能为空")
			return
		}
		ensureLLM(ov).Model = &model
	}

	if req.TrainTargetCount != nil || req.TrainTargetHours != nil ||
		req.TrainMinConfirmed != nil || req.TrainMaxCount != nil {
		tr := ensureTrain(ov)
		if req.TrainTargetCount != nil {
			tr.TargetCount = req.TrainTargetCount
		}
		if req.TrainTargetHours != nil {
			tr.TargetHours = req.TrainTargetHours
		}
		if req.TrainMinConfirmed != nil {
			tr.MinConfirmed = req.TrainMinConfirmed
		}
		if req.TrainMaxCount != nil {
			tr.MaxCount = req.TrainMaxCount
		}
	}

	merged, err := config.SaveOverrides(s.o.CfgPath, ov)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "配置未保存："+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"saved":            true,
		"restart_required": true,
		"notice":           strings.Join(notice, "\n"),
		"config":           configViewOf(merged, s.o.CfgPath),
	})
}

func (s *Server) handleTokenReset(w http.ResponseWriter, r *http.Request) {
	tok, err := ResetToken(s.o.Store.Dir())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "重置令牌失败："+err.Error())
		return
	}
	secret, err := resetSecret(s.o.Store.Dir())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "重置会话密钥失败："+err.Error())
		return
	}
	s.mu.Lock()
	s.tokenHash = sha256.Sum256([]byte(tok))
	s.secret = secret
	s.mu.Unlock()
	s.clearSessionCookie(w)
	writeJSON(w, http.StatusOK, map[string]any{
		"token":  tok,
		"notice": "旧令牌与所有已登录会话已立即失效。请保存新令牌，并用它重新登录。",
	})
}

// ---------- 群列表 ----------

func (s *Server) handleGroups(w http.ResponseWriter, r *http.Request) {
	cfg := s.o.Cfg
	allow := make([]GroupRef, 0, len(cfg.Rules.GroupAllowlist))
	names := map[string]string{}
	if s.o.Groups != nil && len(cfg.Rules.GroupAllowlist) > 0 {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		names = s.o.Groups.GroupNames(ctx, cfg.Rules.GroupAllowlist)
		cancel()
	}
	for _, id := range cfg.Rules.GroupAllowlist {
		allow = append(allow, GroupRef{ID: id, Name: names[id]})
	}
	// 只返回监控白名单本身。面板不再提供「列出账号所在全部群」的能力——
	// 群哨是定向监测，界面上不该出现与监控无关的群（哪怕只是展示）。
	writeJSON(w, http.StatusOK, map[string]any{"groups": allow})
}

// ---------- 日报预览 ----------

func (s *Server) handleDigestPreview(w http.ResponseWriter, r *http.Request) {
	hours := s.o.Cfg.Digest.Hours
	if v := r.URL.Query().Get("hours"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= 168 {
			hours = n
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"hours": hours, "text": s.o.Pipeline.DigestText(hours)})
}
