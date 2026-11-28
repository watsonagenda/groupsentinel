// Package pipeline 是核心：入库 -> 规则初筛 -> 缓冲 -> 批量判定 -> 转发/日报。
package pipeline

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/watsonagenda/groupsentinel/internal/config"
	"github.com/watsonagenda/groupsentinel/internal/llm"
	"github.com/watsonagenda/groupsentinel/internal/model"
	"github.com/watsonagenda/groupsentinel/internal/rules"
	"github.com/watsonagenda/groupsentinel/internal/store"
	"github.com/watsonagenda/groupsentinel/internal/sink"
)

const recentKeep = 5000

type Label struct {
	Seq   int64
	Label string
	TS    int64
}

type Pipeline struct {
	Cfg    *config.Config
	Store  *store.Store
	Rules  *rules.Engine
	LLM    llm.Classifier
	Sink   *sink.Sink
	Log    func(string, ...any)
	// ExtraStatus 允许 app 追加一段运行期状态（如协议端丢弃计数），由 状态 命令展示。
	ExtraStatus func() string

	mu         sync.Mutex
	buf        []model.Message
	recent     map[int64]model.Message
	recentList []int64
	labels     []Label
	lastFlush  time.Time
}

func New(cfg *config.Config, st *store.Store, engine *rules.Engine,
	classifier llm.Classifier, sk *sink.Sink) *Pipeline {
	return &Pipeline{
		Cfg:       cfg,
		Store:     st,
		Rules:     engine,
		LLM:       classifier,
		Sink:      sk,
		Log:       func(string, ...any) {},
		recent:    make(map[int64]model.Message),
		lastFlush: time.Now(),
	}
}

// Ingest 入库并跑规则；返回 true 表示已被规则丢弃。
func (p *Pipeline) Ingest(msg model.Message) (bool, error) {
	rec := &store.Record{
		Uid:        msg.Uid,
		Source:     msg.Source,
		GroupID:    msg.GroupID,
		GroupName:  msg.GroupName,
		SenderID:   msg.SenderID,
		SenderName: msg.SenderName,
		Text:       msg.Text,
		TS:         msg.TS,
	}
	seq, err := p.Store.AppendMessage(rec)
	if err != nil {
		return false, err
	}
	if seq < 0 {
		// 同一 uid 已入库（协议端重复投递）：直接短路，不再走规则和模型
		return true, nil
	}
	msg.Seq = seq
	p.mu.Lock()
	p.rememberLocked(seq, msg)
	d := p.Rules.Evaluate(msg)
	if d.Action == "drop" {
		p.mu.Unlock()
		return true, p.Store.AppendVerdict(store.Verdict{
			Seq: seq, Importance: 1, Category: "rule:" + d.Rule, Reason: d.Reason, By: "rule",
		})
	}
	p.buf = append(p.buf, msg)
	p.mu.Unlock()
	return false, nil
}

func (p *Pipeline) rememberLocked(seq int64, msg model.Message) {
	if _, ok := p.recent[seq]; !ok {
		p.recentList = append(p.recentList, seq)
	}
	p.recent[seq] = msg
	for len(p.recentList) > recentKeep {
		oldest := p.recentList[0]
		p.recentList = p.recentList[1:]
		delete(p.recent, oldest)
	}
}

// MaybeFlush 到达批量大小或等待上限时触发一次判定。
func (p *Pipeline) MaybeFlush(ctx context.Context) error {
	p.mu.Lock()
	n := len(p.buf)
	expired := time.Since(p.lastFlush) >= p.Cfg.BatchTimeout()
	fire := n > 0 && (n >= p.Cfg.LLM.Batch.MaxSize || expired)
	p.mu.Unlock()
	if fire {
		return p.Flush(ctx)
	}
	return nil
}

func (p *Pipeline) Flush(ctx context.Context) error {
	p.mu.Lock()
	batch := p.buf
	p.buf = nil
	p.lastFlush = time.Now()
	examples := p.examplesLocked()
	p.mu.Unlock()
	if len(batch) == 0 {
		return nil
	}
	verdicts, err := p.LLM.Classify(ctx, p.Cfg.LLM.InterestProfile, examples, batch)
	if err != nil {
		p.Log("模型调用失败，本批降级进日报：%v", err)
		for _, m := range batch {
			_ = p.Store.AppendVerdict(store.Verdict{
				Seq: m.Seq, Importance: 2, Category: "模型异常",
				Reason: truncate(err.Error(), 40), By: "fallback",
			})
		}
		return err
	}
	for i, m := range batch {
		v := verdicts[i]
		if err := p.Store.AppendVerdict(store.Verdict{
			Seq: m.Seq, Importance: v.Importance, Category: v.Category,
			Reason: v.Reason, By: v.By,
		}); err != nil {
			p.Log("写判定失败 seq=%d: %v", m.Seq, err)
		}
		if v.Importance >= 3 {
			if err := p.Sink.Forward(ctx, m, v); err != nil {
				p.Log("转发失败 seq=%d: %v", m.Seq, err)
			}
			}
	}
	return nil
}

func (p *Pipeline) examplesLocked() []llm.Example {
	var out []llm.Example
	for i := len(p.labels) - 1; i >= 0 && len(out) < p.Cfg.LLM.MaxExamples; i-- {
		l := p.labels[i]
		msg, ok := p.recent[l.Seq]
		if !ok {
			continue
		}
		out = append(out, llm.Example{Text: msg.Text, Label: l.Label})
	}
	return out
}

// HandleCommand 处理主号私聊命令，返回回复文本。
func (p *Pipeline) HandleCommand(text string) string {
	parts := strings.Fields(text)
	if len(parts) == 0 {
		return ""
	}
	switch parts[0] {
	case "帮助", "help", "?":
		return helpText()
	case "状态":
		return p.statusText()
	case "日报":
		return p.DigestText(24)
	case "重要", "垃圾", "忽略":
		if len(parts) < 2 {
			return "用法：重要 <编号>"
		}
		seq, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil {
			return "编号得是数字"
		}
		label := "不重要"
		if parts[0] == "重要" {
			label = "重要"
		}
		if err := p.Store.AppendLabel(seq, label); err != nil {
			return fmt.Sprintf("记录失败：%v", err)
		}
		p.mu.Lock()
		p.labels = append(p.labels, Label{Seq: seq, Label: label, TS: time.Now().Unix()})
		p.mu.Unlock()
		return "已记录，谢谢你教我"
	case "规则":
		// 正则可以带空格，所以按整体 remainder 解析而不是 Fields
		rest := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), "规则"))
		kindCN, pattern := rest, ""
		if sp := strings.SplitN(rest, " ", 2); len(sp) == 2 {
			kindCN, pattern = sp[0], strings.TrimSpace(sp[1])
		}
		if pattern == "" {
			return "用法：规则 丢弃|关注 <正则>"
		}
		if kindCN != "丢弃" && kindCN != "关注" {
			return "规则类型只支持：丢弃 / 关注"
		}
		kind := "drop"
		if kindCN == "关注" {
			kind = "keep"
		}
		if err := p.Rules.AddExtra(kind, pattern); err != nil {
			return fmt.Sprintf("规则无效：%v", err)
		}
		if err := p.Store.AppendRule(kind, pattern); err != nil {
			p.Log("规则持久化失败：%v", err)
		}
		return fmt.Sprintf("已%s规则：%s", kindCN, pattern)
}
	return helpText()
}

func (p *Pipeline) statusText() string {
	counts, err := p.Store.Counts(time.Now().Add(-24 * time.Hour).Unix())
	if err != nil {
		return fmt.Sprintf("读取统计失败：%v", err)
	}
	p.mu.Lock()
	pending := len(p.buf)
	p.mu.Unlock()
	text := fmt.Sprintf("最近24小时：共 %d 条，立即转发 %d，日报 %d，忽略 %d；待判定 %d 条",
		counts["total"], counts["immediate"], counts["digest"], counts["ignored"], pending)
	if p.ExtraStatus != nil {
		if extra := p.ExtraStatus(); extra != "" {
			text += "\n" + extra
		}
	}
	return text
}

// DigestText 生成一份日报文本。
func (p *Pipeline) DigestText(hours int) string {
	since := time.Now().Add(-time.Duration(hours) * time.Hour).Unix()
	records, bySeq, err := p.Store.ReadAll()
	if err != nil {
		return fmt.Sprintf("读取失败：%v", err)
	}
	counts := map[string]int{"total": 0, "immediate": 0, "digest": 0, "ignored": 0}
	var digest []store.Record
	for _, r := range records {
		if r.TS < since {
			continue
		}
		counts["total"]++
		switch v := bySeq[r.Seq]; {
		case v.Importance >= 3:
			counts["immediate"]++
			// 被限流挡下没转发成功的 3 也必须进日报，否则超限后这些消息就看不见了
			digest = append(digest, r)
		case v.Importance == 2:
			counts["digest"]++
			digest = append(digest, r)
		default:
			counts["ignored"]++
		}
	}
	lines := []string{
		fmt.Sprintf("过去 %d 小时群消息共 %d 条：立即转发 %d / 收入日报 %d / 已忽略 %d",
			hours, counts["total"], counts["immediate"], counts["digest"], counts["ignored"]),
	}
	if len(digest) == 0 {
		return strings.Join(append(lines, "本时段没有中等重要度的消息。", "回复「帮助」查看命令"), "\n")
	}
	start := len(digest) - 20
	if start < 0 {
		start = 0
	}
	lines = append(lines, "本次日报（最近 20 条）：")
	for _, r := range digest[start:] {
		v := bySeq[r.Seq]
		sender := r.SenderName
		if sender == "" {
			sender = r.SenderID
		}
		group := r.GroupName
		if group == "" {
			group = r.GroupID
		}
		lines = append(lines, fmt.Sprintf("- [%d] %s | %s：%s（%s）",
			r.Seq, group, sender, truncate(r.Text, 60), v.Reason))
	}
	lines = append(lines, "纠正方式：回复「重要 编号」/「垃圾 编号」")
	return strings.Join(lines, "\n")
}

func helpText() string {
	return `可用命令（私聊发给群哨）：
状态                最近24小时统计
日报                立即生成一份日报
重要 <编号>         该消息判对了（正面样本）
垃圾 <编号>         该消息不重要（负面样本）
忽略 <编号>         同「垃圾」
规则 丢弃 <正则>     命中即不再送模型
规则 关注 <正则>     命中直接送模型`
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
