// Package rules 实现廉价的、可解释的前置过滤，压低模型调用量。
package rules

import (
	"fmt"
	"regexp"
	"sync"

	"github.com/watsonagenda/groupsentinel/internal/model"
)

// Decision 是一次规则判定的结果。
type Decision struct {
	Action string // "drop" / "keep"
	Reason string
	Rule   string
}

// DynamicRule 是运行期添加的正则规则（来自命令、WebUI 或分析产物）。
type DynamicRule struct {
	Kind    string // drop / keep
	Pattern string
}

// Engine 支持运行期热更新（WebUI/命令），所有读写都经锁保护。
type Engine struct {
	mu sync.RWMutex

	groups map[string]bool
	black  map[string]bool
	white  map[string]bool

	baseDrop []string
	baseKeep []string
	dynamic  []DynamicRule

	drop []*regexp.Regexp
	keep []*regexp.Regexp
}

// New 用显式参数构造引擎，避免与 config 包形成依赖环。
func New(groups, drop, keep, black, white []string) (*Engine, error) {
	e := &Engine{
		groups:   toSet(groups),
		black:    toSet(black),
		white:    toSet(white),
		baseDrop: append([]string(nil), drop...),
		baseKeep: append([]string(nil), keep...),
	}
	if err := e.rebuildLocked(); err != nil {
		return nil, err
	}
	return e, nil
}

// rebuildLocked 按基础规则 + 动态规则重建正则表；调用方须持写锁（或构造期无并发）。
func (e *Engine) rebuildLocked() error {
	drop := make([]*regexp.Regexp, 0, len(e.baseDrop)+len(e.dynamic))
	keep := make([]*regexp.Regexp, 0, len(e.baseKeep)+len(e.dynamic))
	for _, p := range e.baseDrop {
		re, err := regexp.Compile(p)
		if err != nil {
			return fmt.Errorf("忽略规则无效 %q: %w", p, err)
		}
		drop = append(drop, re)
	}
	for _, p := range e.baseKeep {
		re, err := regexp.Compile(p)
		if err != nil {
			return fmt.Errorf("关注规则无效 %q: %w", p, err)
		}
		keep = append(keep, re)
	}
	for _, d := range e.dynamic {
		re, err := regexp.Compile(d.Pattern)
		if err != nil {
			return fmt.Errorf("动态规则无效 %q: %w", d.Pattern, err)
		}
		if d.Kind == "drop" {
			drop = append(drop, re)
		} else {
			keep = append(keep, re)
		}
	}
	e.drop, e.keep = drop, keep
	return nil
}

// SetDynamic 整体替换动态规则集（来自 store.RulesCurrent 的 drop/keep 部分）。
func (e *Engine) SetDynamic(rules []DynamicRule) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.dynamic = append([]DynamicRule(nil), rules...)
	return e.rebuildLocked()
}

// AddExtra 追加一条动态规则（来自运行期命令）。
func (e *Engine) AddExtra(kind, pattern string) error {
	if kind != "drop" && kind != "keep" {
		return fmt.Errorf("规则类型只支持 drop/keep，得到 %q", kind)
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return fmt.Errorf("正则无效 %q: %w", pattern, err)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.dynamic = append(e.dynamic, DynamicRule{Kind: kind, Pattern: pattern})
	if kind == "drop" {
		e.drop = append(e.drop, re)
	} else {
		e.keep = append(e.keep, re)
	}
	return nil
}

// SetGroups 热更新群白名单（WebUI 设置）。
func (e *Engine) SetGroups(groups []string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.groups = toSet(groups)
}

// SetSenders 热更新发送者黑白名单。
func (e *Engine) SetSenders(black, white []string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.black, e.white = toSet(black), toSet(white)
}

// AllowsGroup 报告该群是否在白名单内（入库门槛）。
func (e *Engine) AllowsGroup(groupID string) bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.groups[groupID]
}

// Evaluate 顺序：群白名单 -> 发送者 -> 关注规则 -> 忽略规则 -> 默认送模型。
func (e *Engine) Evaluate(msg model.Message) Decision {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if !e.groups[msg.GroupID] {
		return Decision{"drop", "群不在监控列表", "group_allowlist"}
	}
	if e.white[msg.SenderID] {
		return Decision{"keep", "发送者白名单", "sender_whitelist"}
	}
	if e.black[msg.SenderID] {
		return Decision{"drop", "发送者黑名单", "sender_blacklist"}
	}
	for _, re := range e.keep {
		if re.MatchString(msg.Text) {
			return Decision{"keep", fmt.Sprintf("命中关注规则 /%s/", re.String()), "keep_pattern"}
		}
	}
	for _, re := range e.drop {
		if re.MatchString(msg.Text) {
			return Decision{"drop", fmt.Sprintf("命中忽略规则 /%s/", re.String()), "drop_pattern"}
		}
	}
	return Decision{"keep", "无规则命中，送模型判定", "default"}
}

func toSet(items []string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, it := range items {
		m[it] = true
	}
	return m
}
