// Package config 负责加载与校验配置文件。
//
// 设计约束（安全模型的一部分）：
//   - rules.group_allowlist 非空：只监控显式列出的群；
//   - sink.group_id 非空：转发只进入唯一指定的目标群；
//   - sink.dry_run 缺省为 true：必须显式写 false 才真正外发。
package config

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Account Account `yaml:"account"`
	Source  Source  `yaml:"source"`
	Rules   Rules   `yaml:"rules"`
	LLM     LLM     `yaml:"llm"`
	Sink    Sink    `yaml:"sink"`
	Digest  Digest  `yaml:"digest"`
	Storage Storage `yaml:"storage"`
}

type Digest struct {
	Time  string `yaml:"time"`  // 每日日报推送时间，HH:MM
	Hours int    `yaml:"hours"` // 日报覆盖的小时数
}

type Account struct {
	MasterQQ string `yaml:"master_qq"` // 主号 QQ：识别"目标群里哪条命令是你发的"；群哨没有私聊通道，留空则禁用命令
	BotQQ    string `yaml:"bot_qq"`    // 协议端登录的小号，仅作记录
}

type Source struct {
	Host        string `yaml:"host"`
	Port        int    `yaml:"port"`
	AccessToken string `yaml:"access_token"`
}

type Rules struct {
	GroupAllowlist  []string `yaml:"group_allowlist"`
	DropPatterns    []string `yaml:"drop_patterns"`
	KeepPatterns    []string `yaml:"keep_patterns"`
	SenderBlacklist []string `yaml:"sender_blacklist"`
	SenderWhitelist []string `yaml:"sender_whitelist"`
}

type LLM struct {
	Provider        string  `yaml:"provider"` // openai_compatible / off
	BaseURL         string  `yaml:"base_url"`
	APIKey          string  `yaml:"api_key"`
	Model           string  `yaml:"model"`
	InterestProfile string  `yaml:"interest_profile"`
	MaxExamples     int     `yaml:"max_examples"`
	TimeoutSeconds  int     `yaml:"timeout_seconds"`
	Batch           Batch   `yaml:"batch"`
}

type Batch struct {
	MaxSize        int     `yaml:"max_size"`
	MaxWaitSeconds float64 `yaml:"max_wait_seconds"`
}

type Sink struct {
	GroupID    string `yaml:"group_id"`   // 唯一目标群，转发只进这里
	DryRun     bool   `yaml:"dry_run"`    // 演练模式：只记日志不发送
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

type Storage struct {
	Path string `yaml:"path"` // 数据目录（append-only 日志）
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	cfg := &Config{}
	if err := yaml.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("解析配置 %s: %w", path, err)
	}
	cfg.applyDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (c *Config) applyDefaults() {
	if c.Source.Host == "" {
		c.Source.Host = "0.0.0.0"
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
}

func (c *Config) Validate() error {
	if len(c.Rules.GroupAllowlist) == 0 {
		return errors.New("rules.group_allowlist 不能为空：群哨只监控显式列出的群")
	}
	if c.Sink.GroupID == "" {
		return errors.New("sink.group_id 不能为空：必须指定唯一的目标接收群")
	}
	if c.LLM.Provider != "off" {
		if c.LLM.BaseURL == "" || c.LLM.APIKey == "" || c.LLM.Model == "" {
			return errors.New("llm.base_url / api_key / model 未配置（或把 provider 设为 off）")
		}
	}
	for _, p := range append(append([]string{}, c.Rules.DropPatterns...), c.Rules.KeepPatterns...) {
		if _, err := regexp.Compile(p); err != nil {
			return fmt.Errorf("规则正则无效 %q: %w", p, err)
		}
	}
	return nil
}

func (c *Config) BatchTimeout() time.Duration {
	return time.Duration(c.LLM.Batch.MaxWaitSeconds * float64(time.Second))
}

func (c *Config) LLMTimeout() time.Duration {
	return time.Duration(c.LLM.TimeoutSeconds) * time.Second
}
