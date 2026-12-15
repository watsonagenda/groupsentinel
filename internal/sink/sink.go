// Package sink 负责把重要消息转发到唯一指定的目标群。
//
// 三道闸：dry_run（缺省开）、每小时上限、每日上限。
package sink

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/watsonagenda/groupsentinel/internal/llm"
	"github.com/watsonagenda/groupsentinel/internal/model"
)

// Sender 是转发出口，底层是 OneBot 连接。
type Sender interface {
	SendGroupText(ctx context.Context, group, text string) error
}

type Sink struct {
	GroupID    string
	DryRun     bool
	// GuardTemplateSink 会同时拦住演练关闭与模板目标群，防止运行期热切换后
	// 占位群号进入真实外发路径。这是独立闸门，不依赖启动时的 DryRun 布尔值。
	GuardTemplateSink bool
	MaxPerHour int
	DailyCap   int
	Sender     Sender
	Log        func(string, ...any)

	mu       sync.Mutex
	window   []time.Time
	dayStamp string
	dayCount int
}

// dryRun 读演练开关（锁内读取，WebUI 可热切）。
func (s *Sink) dryRun() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.DryRun || s.GuardTemplateSink
}

// DryRunEnabled 报告当前是否演练模式。
func (s *Sink) DryRunEnabled() bool { return s.dryRun() }

// SetDryRun 热切换演练模式（WebUI 设置页）。
func (s *Sink) SetDryRun(v bool) {
	s.mu.Lock()
	s.DryRun = v
	s.mu.Unlock()
}

// SetLimits 热更新每小时/每日转发上限。
func (s *Sink) SetLimits(perHour, dailyCap int) {
	s.mu.Lock()
	s.MaxPerHour = perHour
	s.DailyCap = dailyCap
	s.mu.Unlock()
}

// Forward 转发一条重要消息；触发限流时静默跳过（内容已在库里，进日报仍可见）。
func (s *Sink) Forward(ctx context.Context, msg model.Message, v llm.Verdict) error {
	_, err := s.TryForward(ctx, msg, v)
	return err
}

// TryForward 转发一条重要消息，并告知调用方是否真的进入了发送路径。
// 演练模式和触发限流都返回 sent=false；只有真实调用 Sender 成功才是 true。
func (s *Sink) TryForward(ctx context.Context, msg model.Message, v llm.Verdict) (bool, error) {
	if s.dryRun() {
		// 演练模式不占用转发配额，否则演练几天会把正式启动后的额度悄悄用掉。
		s.Log("[演练] 将转发到群 %s：%s", s.GroupID, truncate(msg.Text, 60))
		return false, nil
	}
	if !s.reserve() {
		s.Log("触发转发限流，本条留在库里等日报")
		return false, nil
	}
	err := s.Sender.SendGroupText(ctx, s.GroupID, Format(msg, v))
	return err == nil, err
}

func (s *Sink) reserve() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	day := now.Format("2006-01-02")
	if s.dayStamp != day {
		s.dayStamp, s.dayCount = day, 0
	}
	cutoff := now.Add(-time.Hour)
	kept := s.window[:0]
	for _, t := range s.window {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	s.window = kept
	if len(s.window) >= s.MaxPerHour || s.dayCount >= s.DailyCap {
		s.window = kept
		return false
	}
	s.window = append(s.window, now)
	s.dayCount++
	return true
}

// Format 生成转发到目标群的文本。
func Format(msg model.Message, v llm.Verdict) string {
	group := msg.GroupName
	if group == "" {
		group = msg.GroupID
	}
	sender := msg.SenderName
	if sender == "" {
		sender = msg.SenderID
	}
	out := fmt.Sprintf("【群哨】%s / %s\n%s\n理由：%s",
		group, sender, truncate(msg.Text, 200), v.Reason)
	if note := strings.TrimSpace(v.VerifyNote); note != "" {
		out += "\n核实：" + note
	}
	return out
}

// truncate 按 rune 截断，避免把多字节字符切成乱码。
func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
