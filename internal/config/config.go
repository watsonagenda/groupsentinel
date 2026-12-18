// Package config 负责加载与校验配置文件。
//
// 设计约束（安全模型的一部分）：
//   - rules.group_allowlist 非空：只监控显式列出的群；
//   - sink.group_id 非空：转发只进入唯一指定的目标群；
//   - sink.dry_run 缺省为 true：必须显式写 false 才真正外发；
//   - source.access_token 在非回环监听时必须设置：否则任何人都能冒充协议端注入消息。
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Account  Account  `yaml:"account"`
	Source   Source   `yaml:"source"`
	Rules    Rules    `yaml:"rules"`
	LLM      LLM      `yaml:"llm"`
	Activity Activity `yaml:"activity"`
	Cluster  Cluster  `yaml:"cluster"`
	Verify   Verify   `yaml:"verify"`
	Sink     Sink     `yaml:"sink"`
	Digest   Digest   `yaml:"digest"`
	Storage  Storage  `yaml:"storage"`
	WebUI    WebUI    `yaml:"webui"`
	Train    Train    `yaml:"train"`
	App      App      `yaml:"app"`
}

// Activity 是活动偏好策略：用户只看重「简单、能直接参与」的活动。
// 直接领取 / 关键词搜索 / 简单预约 → 自动升级为转发；签到和要花钱/很复杂的活动 → 最多进日报。
type Activity struct {
	Enabled       *bool `yaml:"enabled"`        // 缺省 true：启用活动偏好策略
	PromoteSimple *bool `yaml:"promote_simple"` // 缺省 true：简单活动即使模型只给 2 也升级为转发
	DedupMinutes  *int  `yaml:"dedup_minutes"`  // 缺省 360：同一活动窗口内只转发一次；0 关闭
}

// Cluster 让判定能看到同一发送者的较早消息（同一活动常被拆成几条发，如「水多水多」黑话）。
type Cluster struct {
	Enabled       *bool `yaml:"enabled"`        // 缺省 true
	WindowSeconds int   `yaml:"window_seconds"` // 上文字脉窗口，缺省 600 秒
}

// Verify 是转发前的可选联网核实。默认关闭：开启后消息关键词会发送到搜索服务。
type Verify struct {
	Enabled        *bool          `yaml:"enabled"` // 缺省 false
	Search         VerifySearch   `yaml:"search"`
	LLM            *VerifyLLM     `yaml:"llm"` // 可选：核实用第二个（便宜/免费）模型
	LinkCheck      VerifyLinkCheck `yaml:"link_check"`
	MaxPerHour     int            `yaml:"max_per_hour"`
	DailyCap       int            `yaml:"daily_cap"`
	TimeoutSeconds int            `yaml:"timeout_seconds"`
	MaxResults     int            `yaml:"max_results"`
}

// VerifyLinkCheck 是可选的转发前链接可达性检查；默认关闭，只发 HEAD。
type VerifyLinkCheck struct {
	Enabled        *bool `yaml:"enabled"`
	MaxPerHour     int   `yaml:"max_per_hour"`
	DailyCap       int   `yaml:"daily_cap"`
	TimeoutSeconds int   `yaml:"timeout_seconds"`
}

type VerifySearch struct {
	Provider string `yaml:"provider"` // bocha / zhipu / tavily
	Endpoint string `yaml:"endpoint"` // 可选：覆盖预设 API 地址
	APIKey   string `yaml:"api_key"`  // 建议环境变量 QUNSHAO_VERIFY_SEARCH_KEY
}

type VerifyLLM struct {
	BaseURL        string `yaml:"base_url"`
	APIKey         string `yaml:"api_key"`
	Model          string `yaml:"model"`
	TimeoutSeconds int    `yaml:"timeout_seconds"`
}

type Digest struct {
	Time  string `yaml:"time"`  // 每日日报推送时间，HH:MM
	Hours int    `yaml:"hours"` // 日报覆盖的小时数
}

type Account struct {
	MasterQQ string `yaml:"master_qq"` // 主号 QQ：识别"目标群里哪条命令是你发的"；群哨没有私聊通道，留空则禁用命令
	BotQQ    string `yaml:"bot_qq"`    // 协议端登录的小号，仅作记录
}

func isTemplateGroupID(id string) bool {
	value := strings.TrimSpace(id)
	return value == "" || strings.HasPrefix(strings.ToUpper(value), "REPLACE_")
}

type Source struct {
	Host        string `yaml:"host"`
	Port        int    `yaml:"port"`
	AccessToken string `yaml:"access_token"`
}

const AccessTokenPlaceholder = "REPLACE_WITH_ACCESS_TOKEN"

// IsAccessTokenPlaceholder 只判断一个输入是否仍是可预测的模板值；
// 写入校验与状态展示必须共用它，避免「保存成功但显示未配置」。
func IsAccessTokenPlaceholder(token string) bool {
	return strings.EqualFold(strings.TrimSpace(token), AccessTokenPlaceholder)
}

// IsTemplateGroupID 暴露模板/空群号判定，供运行时按红线强制演练。
func IsTemplateGroupID(id string) bool {
	return isTemplateGroupID(id)
}

// AccessTokenConfigured 区分"文件里有占位符"和"用户真的配置了令牌"。
func AccessTokenConfigured(token string) bool {
	// 占位符大小写变体也当占位符：与白名单/目标群的 REPLACE_ 前缀判断
	// 保持一致，否则同一个「没填完」会出现两种结论。
	return strings.TrimSpace(token) != "" && !IsAccessTokenPlaceholder(token)
}

// LLMKeyConfigured 区分空白占位文本和真实模型密钥。
func LLMKeyConfigured(key string) bool {
	return strings.TrimSpace(key) != ""
}

func groupAllowlistNeedsSetup(groups []string) bool {
	if len(groups) == 0 {
		return true
	}
	for _, group := range groups {
		if isTemplateGroupID(group) {
			return true
		}
	}
	return false
}

type Rules struct {
	GroupAllowlist  []string `yaml:"group_allowlist"`
	DropPatterns    []string `yaml:"drop_patterns"`
	KeepPatterns    []string `yaml:"keep_patterns"`
	SenderBlacklist []string `yaml:"sender_blacklist"`
	SenderWhitelist []string `yaml:"sender_whitelist"`
}

type LLM struct {
	Provider               string  `yaml:"provider"` // openai_compatible / off
	BaseURL                string  `yaml:"base_url"`
	APIKey                 string  `yaml:"api_key"`
	Model                  string  `yaml:"model"`
	InterestProfile        string  `yaml:"interest_profile"`
	MaxExamples            int     `yaml:"max_examples"`
	TimeoutSeconds         int     `yaml:"timeout_seconds"`
	AnalysisTimeoutSeconds int     `yaml:"analysis_timeout_seconds"`
	AnalyzeMaxCards        int     `yaml:"analyze_max_cards"`
	Batch                  Batch   `yaml:"batch"`
}

type Batch struct {
	MaxSize        int     `yaml:"max_size"`
	MaxWaitSeconds float64 `yaml:"max_wait_seconds"`
}

type Sink struct {
	GroupID    string `yaml:"group_id"`    // 唯一目标群，转发只进这里
	DryRun     bool   `yaml:"dry_run"`     // 演练模式：只记日志不发送
	MaxPerHour int    `yaml:"max_per_hour"` // 目标群每小时转发上限
	DailyCap   int    `yaml:"daily_cap"`    // 每日转发总量上限
}

// UnmarshalYAML 让 dry_run 缺省为 true：配置里不写这个键就是演练模式。
func (s *Sink) UnmarshalYAML(value *yaml.Node) error {
	type plain Sink
	aux := plain{DryRun: true}
	if err := value.Decode(&aux); err != nil {
		return err
	}
	*s = Sink(aux)
	return nil
}

type WebUI struct {
	Enabled     *bool  `yaml:"enabled"` // 缺省启用
	Host        string `yaml:"host"`
	Port        int    `yaml:"port"`
	AllowRemote bool   `yaml:"allow_remote"`
	SessionDays int    `yaml:"session_days"`
}

// WebUIEnabled 报告管理面板是否启用（缺省开）。
func (c *Config) WebUIEnabled() bool {
	return c.WebUI.Enabled == nil || *c.WebUI.Enabled
}

// App 是「一个软件」模式（qunshao app）的配置：把协议端、模型代理等
// 伴随进程交给监督器代管——打开全部拉起并在断链时自动补起，退出全部关闭。
type App struct {
	OpenBrowser *bool          `yaml:"open_browser"` // 启动后打开管理面板（缺省 true）
	Companions  []AppCompanion `yaml:"companions"`
	Restart     AppRestart     `yaml:"restart"`
}

// AppCompanion 是一个伴随进程。
type AppCompanion struct {
	Name    string   `yaml:"name"`
	Enabled *bool    `yaml:"enabled"` // 缺省 true
	Command []string `yaml:"command"` // 命令与参数，如 ["node", "proxy.mjs"]
	Dir     string   `yaml:"dir"`     // 工作目录，支持 ~；相对路径相对配置文件目录
	Log     string   `yaml:"log"`     // 日志路径，缺省 <storage>/app-logs/<name>.log
	Port    int      `yaml:"port"`    // >0 时按本机 TCP 端口做健康检查
	Health  string   `yaml:"health"`  // process / tcp / onebot，缺省按 port 推断
}

// EnabledValue 报告伴随进程是否启用（缺省启用）。
func (c AppCompanion) EnabledValue() bool { return c.Enabled == nil || *c.Enabled }

// AppRestart 约束自动重启，防止崩溃循环拖垮机器。
type AppRestart struct {
	MaxRestarts       int `yaml:"max_restarts"`        // 窗口内最多自动重启次数（缺省 5）
	WindowMinutes     int `yaml:"window_minutes"`      // 统计窗口（缺省 30 分钟）
	MinBackoffSeconds int `yaml:"min_backoff_seconds"` // 退避起点（缺省 2 秒）
	MaxBackoffSeconds int `yaml:"max_backoff_seconds"` // 退避上限（缺省 120 秒）
}

// OpenBrowserEnabled 报告 app 模式启动后是否自动打开管理面板（缺省打开）。
func (c *Config) OpenBrowserEnabled() bool { return c.App.OpenBrowser == nil || *c.App.OpenBrowser }

// ActivityEnabled 报告活动偏好策略是否启用（缺省启用）。
func (c *Config) ActivityEnabled() bool { return c.Activity.Enabled == nil || *c.Activity.Enabled }

// ActivityPromoteEnabled 报告简单活动是否允许升级为转发（缺省允许）。
func (c *Config) ActivityPromoteEnabled() bool {
	return c.Activity.PromoteSimple == nil || *c.Activity.PromoteSimple
}

// ActivityDedupWindow 报告跨批次活动去重窗口；0 表示关闭。
func (c *Config) ActivityDedupWindow() time.Duration {
	if c.Activity.DedupMinutes == nil {
		return 0
	}
	return time.Duration(*c.Activity.DedupMinutes) * time.Minute
}

// ClusterEnabled 报告是否启用「同一发送者上文」聚类（缺省启用）。
func (c *Config) ClusterEnabled() bool { return c.Cluster.Enabled == nil || *c.Cluster.Enabled }

// VerifyEnabled 报告是否启用转发前核实（缺省关闭）。
func (c *Config) VerifyEnabled() bool { return c.Verify.Enabled != nil && *c.Verify.Enabled }

// LinkCheckEnabled 报告转发前是否检查活动链接可达性（缺省关闭）。
func (c *Config) LinkCheckEnabled() bool {
	return c.Verify.LinkCheck.Enabled != nil && *c.Verify.LinkCheck.Enabled
}

// VerifyTimeout 是单条核实（搜索 + 判定）的总超时。
func (c *Config) VerifyTimeout() time.Duration {
	return time.Duration(c.Verify.TimeoutSeconds) * time.Second
}

// Train 是采样训练模式的默认参数。
type Train struct {
	TargetCount  int `yaml:"target_count" json:"target_count"`   // 采样条数（到量即停）
	TargetHours  int `yaml:"target_hours" json:"target_hours"`   // 采样时长（与条数先到为准）
	MaxCount     int `yaml:"max_count" json:"max_count"`         // 条数硬上限
	MinConfirmed int `yaml:"min_confirmed" json:"min_confirmed"` // 允许分析的最少人工确认数
}

type Storage struct {
	Path string `yaml:"path"` // 数据目录（append-only 日志）
}

// Overrides 是 WebUI 管理的配置覆盖层（config.overrides.yaml）。
// 全部字段用指针：文件里没写的键表示"不改"，与 dry_run 等零值语义天然兼容。
// 覆盖层优先于 config.yaml，环境变量再优先于两者。
type Overrides struct {
	Rules  *RulesOverride  `yaml:"rules,omitempty"`
	LLM    *LLMOverride    `yaml:"llm,omitempty"`
	Sink   *SinkOverride   `yaml:"sink,omitempty"`
	Source *SourceOverride `yaml:"source,omitempty"`
	Train  *TrainOverride  `yaml:"train,omitempty"`
	WebUI  *WebUIOverride  `yaml:"webui,omitempty"`
	Digest *DigestOverride `yaml:"digest,omitempty"`
	App    *AppOverride    `yaml:"app,omitempty"`
}

type RulesOverride struct {
	GroupAllowlist  *[]string `yaml:"group_allowlist,omitempty"`
	DropPatterns    *[]string `yaml:"drop_patterns,omitempty"`
	KeepPatterns    *[]string `yaml:"keep_patterns,omitempty"`
	SenderBlacklist *[]string `yaml:"sender_blacklist,omitempty"`
	SenderWhitelist *[]string `yaml:"sender_whitelist,omitempty"`
}

type LLMOverride struct {
	Provider               *string `yaml:"provider,omitempty"`
	BaseURL                *string `yaml:"base_url,omitempty"`
	APIKey                 *string `yaml:"api_key,omitempty"`
	Model                  *string `yaml:"model,omitempty"`
	InterestProfile        *string `yaml:"interest_profile,omitempty"`
	MaxExamples            *int    `yaml:"max_examples,omitempty"`
	TimeoutSeconds         *int    `yaml:"timeout_seconds,omitempty"`
	AnalysisTimeoutSeconds *int    `yaml:"analysis_timeout_seconds,omitempty"`
	AnalyzeMaxCards        *int    `yaml:"analyze_max_cards,omitempty"`
}

type SinkOverride struct {
	GroupID    *string `yaml:"group_id,omitempty"`
	DryRun     *bool   `yaml:"dry_run,omitempty"` // 指针！缺键绝不等于 false
	MaxPerHour *int    `yaml:"max_per_hour,omitempty"`
	DailyCap   *int    `yaml:"daily_cap,omitempty"`
}

type SourceOverride struct {
	AccessToken *string `yaml:"access_token,omitempty"`
}

type TrainOverride struct {
	TargetCount  *int `yaml:"target_count,omitempty"`
	TargetHours  *int `yaml:"target_hours,omitempty"`
	MaxCount     *int `yaml:"max_count,omitempty"`
	MinConfirmed *int `yaml:"min_confirmed,omitempty"`
}

type WebUIOverride struct {
	Enabled     *bool   `yaml:"enabled,omitempty"`
	Host        *string `yaml:"host,omitempty"`
	Port        *int    `yaml:"port,omitempty"`
	AllowRemote *bool   `yaml:"allow_remote,omitempty"`
	SessionDays *int    `yaml:"session_days,omitempty"`
}

type DigestOverride struct {
	Time  *string `yaml:"time,omitempty"`
	Hours *int    `yaml:"hours,omitempty"`
}

type AppOverride struct {
	OpenBrowser *bool             `yaml:"open_browser,omitempty"`
	Companions  *[]AppCompanion   `yaml:"companions,omitempty"`
	Restart     *RestartOverride  `yaml:"restart,omitempty"`
}

type RestartOverride struct {
	MaxRestarts       *int `yaml:"max_restarts,omitempty"`
	WindowMinutes     *int `yaml:"window_minutes,omitempty"`
	MinBackoffSeconds *int `yaml:"min_backoff_seconds,omitempty"`
	MaxBackoffSeconds *int `yaml:"max_backoff_seconds,omitempty"`
}

func (o *Overrides) applyTo(c *Config) {
	if o == nil {
		return
	}
	if r := o.Rules; r != nil {
		if r.GroupAllowlist != nil {
			c.Rules.GroupAllowlist = *r.GroupAllowlist
		}
		if r.DropPatterns != nil {
			c.Rules.DropPatterns = *r.DropPatterns
		}
		if r.KeepPatterns != nil {
			c.Rules.KeepPatterns = *r.KeepPatterns
		}
		if r.SenderBlacklist != nil {
			c.Rules.SenderBlacklist = *r.SenderBlacklist
		}
		if r.SenderWhitelist != nil {
			c.Rules.SenderWhitelist = *r.SenderWhitelist
		}
	}
	if l := o.LLM; l != nil {
		if l.Provider != nil {
			c.LLM.Provider = *l.Provider
		}
		if l.BaseURL != nil {
			c.LLM.BaseURL = *l.BaseURL
		}
		if l.APIKey != nil {
			c.LLM.APIKey = *l.APIKey
		}
		if l.Model != nil {
			c.LLM.Model = *l.Model
		}
		if l.InterestProfile != nil {
			c.LLM.InterestProfile = *l.InterestProfile
		}
		if l.MaxExamples != nil {
			c.LLM.MaxExamples = *l.MaxExamples
		}
		if l.TimeoutSeconds != nil {
			c.LLM.TimeoutSeconds = *l.TimeoutSeconds
		}
		if l.AnalysisTimeoutSeconds != nil {
			c.LLM.AnalysisTimeoutSeconds = *l.AnalysisTimeoutSeconds
		}
		if l.AnalyzeMaxCards != nil {
			c.LLM.AnalyzeMaxCards = *l.AnalyzeMaxCards
		}
	}
	if s := o.Sink; s != nil {
		if s.GroupID != nil {
			c.Sink.GroupID = *s.GroupID
		}
		if s.DryRun != nil {
			c.Sink.DryRun = *s.DryRun
		}
		if s.MaxPerHour != nil {
			c.Sink.MaxPerHour = *s.MaxPerHour
		}
		if s.DailyCap != nil {
			c.Sink.DailyCap = *s.DailyCap
		}
	}
	if src := o.Source; src != nil && src.AccessToken != nil {
		c.Source.AccessToken = *src.AccessToken
	}
	if t := o.Train; t != nil {
		if t.TargetCount != nil {
			c.Train.TargetCount = *t.TargetCount
		}
		if t.TargetHours != nil {
			c.Train.TargetHours = *t.TargetHours
		}
		if t.MaxCount != nil {
			c.Train.MaxCount = *t.MaxCount
		}
		if t.MinConfirmed != nil {
			c.Train.MinConfirmed = *t.MinConfirmed
		}
	}
	if w := o.WebUI; w != nil {
		if w.Enabled != nil {
			c.WebUI.Enabled = w.Enabled
		}
		if w.Host != nil {
			c.WebUI.Host = *w.Host
		}
		if w.Port != nil {
			c.WebUI.Port = *w.Port
		}
		if w.AllowRemote != nil {
			c.WebUI.AllowRemote = *w.AllowRemote
		}
		if w.SessionDays != nil {
			c.WebUI.SessionDays = *w.SessionDays
		}
	}
	if d := o.Digest; d != nil {
		if d.Time != nil {
			c.Digest.Time = *d.Time
		}
		if d.Hours != nil {
			c.Digest.Hours = *d.Hours
		}
	}
	if a := o.App; a != nil {
		if a.OpenBrowser != nil {
			c.App.OpenBrowser = a.OpenBrowser
		}
		if a.Companions != nil {
			c.App.Companions = append([]AppCompanion(nil), (*a.Companions)...)
		}
		if r := a.Restart; r != nil {
			if r.MaxRestarts != nil {
				c.App.Restart.MaxRestarts = *r.MaxRestarts
			}
			if r.WindowMinutes != nil {
				c.App.Restart.WindowMinutes = *r.WindowMinutes
			}
			if r.MinBackoffSeconds != nil {
				c.App.Restart.MinBackoffSeconds = *r.MinBackoffSeconds
			}
			if r.MaxBackoffSeconds != nil {
				c.App.Restart.MaxBackoffSeconds = *r.MaxBackoffSeconds
			}
		}
	}
}

func Load(path string) (*Config, error) {
	cfg, _, err := load(path, false)
	return cfg, err
}

// LoadForSetup 供首次配置（qunshao webui）使用：宽松校验，返回尚缺的配置项。
func LoadForSetup(path string) (*Config, []string, error) {
	return load(path, true)
}

func load(path string, setup bool) (*Config, []string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	cfg := &Config{}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, nil, fmt.Errorf("解析配置 %s: %w", path, err)
	}
	ov, err := LoadOverrides(path)
	if err != nil {
		return nil, nil, err
	}
	ov.applyTo(cfg)
	cfg.applyDefaults()
	applyEnv(cfg)
	cfg.forceTemplateSinkSafety()
	if setup {
		if err := validateLLMBaseURL(cfg.LLM.BaseURL); err != nil {
			return nil, nil, err
		}
		return cfg, cfg.missingForSetup(), nil
	}
	if err := cfg.Validate(); err != nil {
		return nil, nil, err
	}
	return cfg, nil, nil
}

// MissingForSetup 列出首次配置还需要填写的项（供面板展示）。
func (c *Config) MissingForSetup() []string { return c.missingForSetup() }

func (c *Config) missingForSetup() []string {
	var out []string
	if groupAllowlistNeedsSetup(c.Rules.GroupAllowlist) {
		out = append(out, "rules.group_allowlist：要监控哪些群")
	}
	if c.Sink.GroupID == "" || isTemplateGroupID(c.Sink.GroupID) {
		out = append(out, "sink.group_id：唯一的目标群")
	}
	if !AccessTokenConfigured(c.Source.AccessToken) {
		out = append(out, "source.access_token：协议端访问令牌")
	}
	if c.LLM.Provider != "off" && (c.LLM.BaseURL == "" || !LLMKeyConfigured(c.LLM.APIKey) || c.LLM.Model == "") {
		out = append(out, "llm：分类模型配置（base_url / api_key / model）")
	}
	return out
}

// forceTemplateSinkSafety 把模板目标群钉在演练模式。闸门必须跟配置走，
// 否则普通 run / webui 首配模式里显式写出的 dry_run:false 可能在装配前漏掉。
func (c *Config) forceTemplateSinkSafety() {
	if isTemplateGroupID(c.Sink.GroupID) {
		c.Sink.DryRun = true
	}
}

// applyEnv 用环境变量注入密钥（优先于文件，避免密钥落盘）。
func applyEnv(c *Config) {
	if v := strings.TrimSpace(os.Getenv("QUNSHAO_LLM_API_KEY")); v != "" {
		c.LLM.APIKey = v
	}
	if v := strings.TrimSpace(os.Getenv("QUNSHAO_SOURCE_ACCESS_TOKEN")); v != "" {
		c.Source.AccessToken = v
	}
	if v := strings.TrimSpace(os.Getenv("QUNSHAO_VERIFY_SEARCH_KEY")); v != "" {
		c.Verify.Search.APIKey = v
	}
	if v := strings.TrimSpace(os.Getenv("QUNSHAO_VERIFY_LLM_API_KEY")); v != "" && c.Verify.LLM != nil {
		c.Verify.LLM.APIKey = v
	}
}

func (c *Config) applyDefaults() {
	if c.Source.Host == "" {
		c.Source.Host = "127.0.0.1"
	}
	if c.Source.Port == 0 {
		c.Source.Port = 8091
	}
	if c.LLM.Provider == "" {
		c.LLM.Provider = "openai_compatible"
	}
	if c.LLM.MaxExamples == 0 {
		c.LLM.MaxExamples = 8
	}
	if c.LLM.TimeoutSeconds == 0 {
		c.LLM.TimeoutSeconds = 30
	}
	if c.LLM.AnalysisTimeoutSeconds == 0 {
		c.LLM.AnalysisTimeoutSeconds = 120
	}
	if c.LLM.AnalyzeMaxCards == 0 {
		c.LLM.AnalyzeMaxCards = 200
	}
	if c.LLM.Batch.MaxSize == 0 {
		c.LLM.Batch.MaxSize = 15
	}
	if c.LLM.Batch.MaxWaitSeconds == 0 {
		c.LLM.Batch.MaxWaitSeconds = 20
	}
	if c.Sink.MaxPerHour <= 0 {
		c.Sink.MaxPerHour = 20
	}
	if c.Sink.DailyCap <= 0 {
		c.Sink.DailyCap = 200
	}
	if c.Storage.Path == "" {
		c.Storage.Path = "data"
	}
	if c.Digest.Time == "" {
		c.Digest.Time = "21:00"
	}
	if c.Digest.Hours <= 0 {
		c.Digest.Hours = 24
	}
	if c.WebUI.Host == "" {
		c.WebUI.Host = "127.0.0.1"
	}
	if c.WebUI.Port == 0 {
		c.WebUI.Port = 8092
	}
	if c.WebUI.SessionDays == 0 {
		c.WebUI.SessionDays = 7
	}
	if c.Train.TargetCount == 0 {
		c.Train.TargetCount = 400
	}
	if c.Train.TargetHours == 0 {
		c.Train.TargetHours = 168
	}
	if c.Train.MaxCount == 0 {
		c.Train.MaxCount = 1000
	}
	if c.Train.MinConfirmed == 0 {
		c.Train.MinConfirmed = 30
	}
	if c.Cluster.WindowSeconds <= 0 {
		c.Cluster.WindowSeconds = 600
	}
	if c.Activity.DedupMinutes == nil {
		minutes := 360
		c.Activity.DedupMinutes = &minutes
	}
	if c.Verify.MaxPerHour <= 0 {
		c.Verify.MaxPerHour = 10
	}
	if c.Verify.DailyCap <= 0 {
		c.Verify.DailyCap = 50
	}
	if c.Verify.TimeoutSeconds <= 0 {
		c.Verify.TimeoutSeconds = 12
	}
	if c.Verify.MaxResults <= 0 {
		c.Verify.MaxResults = 5
	}
	if c.Verify.LinkCheck.MaxPerHour == 0 {
		c.Verify.LinkCheck.MaxPerHour = 20
	}
	if c.Verify.LinkCheck.DailyCap == 0 {
		c.Verify.LinkCheck.DailyCap = 100
	}
	if c.Verify.LinkCheck.TimeoutSeconds == 0 {
		c.Verify.LinkCheck.TimeoutSeconds = 5
	}
	if c.Verify.LLM != nil && c.Verify.LLM.TimeoutSeconds <= 0 {
		c.Verify.LLM.TimeoutSeconds = c.Verify.TimeoutSeconds
	}
	if c.App.Restart.MaxRestarts <= 0 {
		c.App.Restart.MaxRestarts = 5
	}
	if c.App.Restart.WindowMinutes <= 0 {
		c.App.Restart.WindowMinutes = 30
	}
	if c.App.Restart.MinBackoffSeconds <= 0 {
		c.App.Restart.MinBackoffSeconds = 2
	}
	if c.App.Restart.MaxBackoffSeconds <= 0 {
		c.App.Restart.MaxBackoffSeconds = 120
	}
	if c.App.Restart.MaxBackoffSeconds < c.App.Restart.MinBackoffSeconds {
		c.App.Restart.MaxBackoffSeconds = c.App.Restart.MinBackoffSeconds
	}
}

func (c *Config) Validate() error {
	c.forceTemplateSinkSafety()
	allowlistValid := len(c.Rules.GroupAllowlist) > 0
	for _, group := range c.Rules.GroupAllowlist {
		if isTemplateGroupID(group) {
			allowlistValid = false
			break
		}
	}
	if !allowlistValid {
		return errors.New("rules.group_allowlist 不能为空：群哨只监控显式列出的群")
	}
	if isTemplateGroupID(c.Sink.GroupID) {
		return errors.New("sink.group_id 仍是模板占位符：必须指定唯一的目标接收群")
	}
	if err := validateLLMBaseURL(c.LLM.BaseURL); err != nil {
		return err
	}
	if c.LLM.Provider != "off" {
		if c.LLM.BaseURL == "" || !LLMKeyConfigured(c.LLM.APIKey) || c.LLM.Model == "" {
			return errors.New("llm.base_url / api_key / model 未配置（或把 provider 设为 off）")
		}
	}
	for _, p := range append(append([]string{}, c.Rules.DropPatterns...), c.Rules.KeepPatterns...) {
		if _, err := regexp.Compile(p); err != nil {
			return fmt.Errorf("规则正则无效 %q: %w", p, err)
		}
	}
	if !AccessTokenConfigured(c.Source.AccessToken) && !isLoopbackHost(c.Source.Host) {
		return errors.New("source.access_token 不能为空或仍是模板占位符：OneBot 监听非回环地址时必须设置 token，否则任何人都能冒充协议端注入消息")
	}
	if c.WebUI.Port < 0 || c.WebUI.Port > 65535 {
		return fmt.Errorf("webui.port 无效：%d", c.WebUI.Port)
	}
	if !isLoopbackHost(c.WebUI.Host) && !c.WebUI.AllowRemote {
		return errors.New("webui.host 不是回环地址：如确需局域网访问管理面板，请显式设置 webui.allow_remote: true，并自行承担未加密传输的风险")
	}
	if c.Train.TargetCount > c.Train.MaxCount {
		return fmt.Errorf("train.target_count (%d) 超过 train.max_count (%d)", c.Train.TargetCount, c.Train.MaxCount)
	}
	if c.Cluster.WindowSeconds < 30 || c.Cluster.WindowSeconds > 86400 {
		return fmt.Errorf("cluster.window_seconds 应在 30–86400 秒之间（当前 %d）", c.Cluster.WindowSeconds)
	}
	if c.Activity.DedupMinutes != nil {
		minutes := *c.Activity.DedupMinutes
		if minutes < 0 || minutes > 10080 {
			return fmt.Errorf("activity.dedup_minutes 应为 0（关闭）或 1–10080 分钟（当前 %d）", minutes)
		}
	}
	if c.VerifyEnabled() {
		switch strings.ToLower(strings.TrimSpace(c.Verify.Search.Provider)) {
		case "bocha", "zhipu", "tavily":
		default:
			return fmt.Errorf("verify.search.provider 无效：%q（可选 bocha / zhipu / tavily）", c.Verify.Search.Provider)
		}
		if strings.TrimSpace(c.Verify.Search.APIKey) == "" {
			return errors.New("verify.search.api_key 未配置（可用环境变量 QUNSHAO_VERIFY_SEARCH_KEY）")
		}
		if c.LLM.Provider == "off" && c.Verify.LLM == nil {
			return errors.New("verify.enabled 需要可用的分类模型，或单独配置 verify.llm")
		}
		if c.Verify.LLM != nil && (c.Verify.LLM.BaseURL == "" || c.Verify.LLM.APIKey == "" || c.Verify.LLM.Model == "") {
			return errors.New("verify.llm 配置不完整：base_url / api_key / model 要么都填，要么整节删掉（用主模型核实）")
		}
	if c.LinkCheckEnabled() {
		if c.Verify.LinkCheck.TimeoutSeconds < 1 || c.Verify.LinkCheck.TimeoutSeconds > 30 {
			return fmt.Errorf("verify.link_check.timeout_seconds 应在 1–30 秒之间（当前 %d）", c.Verify.LinkCheck.TimeoutSeconds)
		}
		if c.Verify.LinkCheck.MaxPerHour < 1 || c.Verify.LinkCheck.MaxPerHour > 200 {
			return fmt.Errorf("verify.link_check.max_per_hour 应在 1–200 次之间（当前 %d）", c.Verify.LinkCheck.MaxPerHour)
		}
		if c.Verify.LinkCheck.DailyCap < 1 || c.Verify.LinkCheck.DailyCap > 2000 {
			return fmt.Errorf("verify.link_check.daily_cap 应在 1–2000 次之间（当前 %d）", c.Verify.LinkCheck.DailyCap)
		}
	}
	}
	return nil
}

func validateLLMBaseURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return errors.New("llm.base_url 必须是含 host 的 HTTP(S) 地址，且不能带 userinfo、query 或 fragment")
	}
	// 裸 # / 裸 ? 会被 url.Parse 静默吃掉，Fragment 与 RawFragment 都仍是空串
	// （CI 实测：https://example.com/v1# → fragment="" rawfragment=""）。
	// 唯一的痕迹是重新序列化后这些字符消失：合法 URL 必须 round-trip 与输入等价。
	if u.String() != raw {
		return errors.New("llm.base_url 必须是含 host 的 HTTP(S) 地址，且不能带 userinfo、query 或 fragment")
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
	default:
		return errors.New("llm.base_url 只支持 HTTP(S)")
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return errors.New("llm.base_url 的端口必须在 1–65535 之间")
		}
	}
	return nil
}

func isLoopbackHost(h string) bool {
	h = strings.ToLower(strings.TrimSpace(h))
	switch h {
	case "", "127.0.0.1", "localhost", "::1", "[::1]":
		return true
	}
	return false
}

func (c *Config) BatchTimeout() time.Duration {
	return time.Duration(c.LLM.Batch.MaxWaitSeconds * float64(time.Second))
}

func (c *Config) LLMTimeout() time.Duration {
	return time.Duration(c.LLM.TimeoutSeconds) * time.Second
}

// AnalyzeTimeout 是分析（画像/规则提炼）单次调用的超时。
func (c *Config) AnalyzeTimeout() time.Duration {
	return time.Duration(c.LLM.AnalysisTimeoutSeconds) * time.Second
}

// OverridesPathFor 返回与 config.yaml 同目录的覆盖层路径。
func OverridesPathFor(cfgPath string) string {
	return filepath.Join(filepath.Dir(cfgPath), "config.overrides.yaml")
}

// LoadOverrides 读取覆盖层；文件不存在返回空覆盖。
func LoadOverrides(cfgPath string) (*Overrides, error) {
	data, err := os.ReadFile(OverridesPathFor(cfgPath))
	if err != nil {
		if os.IsNotExist(err) {
			return &Overrides{}, nil
		}
		return nil, err
	}
	ov := &Overrides{}
	if err := yaml.Unmarshal(data, ov); err != nil {
		return nil, fmt.Errorf("解析配置覆盖 %s: %w", OverridesPathFor(cfgPath), err)
	}
	return ov, nil
}

// SaveOverrides 校验"config.yaml + 新覆盖"的合并结果，通过后原子写入覆盖层。
// 返回合并后的完整配置，供调用方热应用。
func SaveOverrides(cfgPath string, ov *Overrides) (*Config, error) {
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		return nil, err
	}
	merged := &Config{}
	if err := yaml.Unmarshal(data, merged); err != nil {
		return nil, fmt.Errorf("解析配置 %s: %w", cfgPath, err)
	}
	ov.applyTo(merged)
	merged.applyDefaults()
	applyEnv(merged)
	if err := merged.Validate(); err != nil {
		return nil, err
	}
	out, err := yaml.Marshal(ov)
	if err != nil {
		return nil, err
	}
	body := append([]byte("# 由群哨 WebUI 生成：这里的值覆盖 config.yaml 中的同名配置，删除本文件即全部恢复。\n"), out...)
	tmpFile, err := os.CreateTemp(filepath.Dir(cfgPath), ".config.overrides-*.tmp")
	if err != nil {
		return nil, err
	}
	tmp := tmpFile.Name()
	defer os.Remove(tmp)
	if err := tmpFile.Chmod(0o600); err != nil {
		_ = tmpFile.Close()
		return nil, err
	}
	if _, err := tmpFile.Write(body); err != nil {
		_ = tmpFile.Close()
		return nil, err
	}
	if err := tmpFile.Close(); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, OverridesPathFor(cfgPath)); err != nil {
		return nil, err
	}
	return merged, nil
}
