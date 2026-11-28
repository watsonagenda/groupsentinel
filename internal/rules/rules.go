// Package rules 实现廉价的、可解释的前置过滤，压低模型调用量。
package rules

import (
	"fmt"
	"regexp"

	"github.com/watsonagenda/groupsentinel/internal/model"
)

// Decision 是一次规则判定的结果。
type Decision struct {
	Action string // "drop" / "keep"
	Reason string
	Rule   string
}

type Engine struct {
	groups map[string]bool
	black  map[string]bool
	white  map[string]bool
	drop   []*regexp.Regexp
	keep   []*regexp.Regexp
}

// New 用显式参数构造引擎，避免与 config 包形成依赖环。
func New(groups, drop, keep, black, white []string) (*Engine, error) {
	e := &Engine{
		groups: toSet(groups),
		black:  toSet(black),
		white:  toSet(white),
	}
	for _, p := range drop {
		re, err := regexp.Compile(p)
		if err != nil {
			return nil, fmt.Errorf("忽略规则无效 %q: %w", p, err)
		}
		e.drop = append(e.drop, re)
	}
	for _, p := range keep {
		re, err := regexp.Compile(p)
		if err != nil {
			return nil, fmt.Errorf("关注规则无效 %q: %w", p, err)
		}
		e.keep = append(e.keep, re)
	}
	return e, nil
}

// AddExtra 追加一条动态规则（来自运行期命令，持久化在数据目录）。
func (e *Engine) AddExtra(kind, pattern string) error {
	re, err := regexp.Compile(pattern)
	if err != nil {
		return fmt.Errorf("正则无效 %q: %w", pattern, err)
	}
	if kind == "drop" {
		e.drop = append(e.drop, re)
	} else {
		e.keep = append(e.keep, re)
	}
	return nil
}

// Evaluate 顺序：群白名单 -> 发送者 -> 关注规则 -> 忽略规则 -> 默认送模型。
func (e *Engine) Evaluate(msg model.Message) Decision {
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
