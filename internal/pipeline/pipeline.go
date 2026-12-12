// Package pipeline 是核心：入库 -> 规则初筛 -> 缓冲 -> 批量判定 -> 转发/日报。
package pipeline

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/watsonagenda/groupsentinel/internal/config"
	"github.com/watsonagenda/groupsentinel/internal/llm"
	"github.com/watsonagenda/groupsentinel/internal/model"
	"github.com/watsonagenda/groupsentinel/internal/rules"
	"github.com/watsonagenda/groupsentinel/internal/sink"
	"github.com/watsonagenda/groupsentinel/internal/store"
	"github.com/watsonagenda/groupsentinel/internal/verify"
)

const recentKeep = 5000

type Pipeline struct {
	Cfg   *config.Config
	Store *store.Store
	Rules *rules.Engine
	LLM   llm.Classifier
	Sink  *sink.Sink
	Log   func(string, ...any)
	// ExtraStatus 允许 app 追加一段运行期状态（如协议端丢弃计数），由 状态 命令展示。
	ExtraStatus func() string
	// TrainSessionFor 在消息入库前调用：返回当前活跃训练会话 ID（空=常规运行）。
	// 在入库时打标，Flush 只信这个标记，避免训练样本在会话边界被误转发。
	TrainSessionFor func(model.Message) string
	// OnIngest 在一条新消息成功入库后调用（供训练会话计数）。
	OnIngest func(seq int64)

	mu           sync.Mutex
	buf          []model.Message
	recent       map[int64]model.Message
	recentList   []int64
	labels       []store.LabelRecord
	profile      string
	hints        []string
	analysisEx   []llm.Example
	lastFlush    time.Time
	verifier     Verifier
	seenActivity map[string]time.Time
}

// Verifier 在重要消息转发前做可选核实；internal/verify.Service 实现它。
type Verifier interface {
	Verify(ctx context.Context, msg model.Message, v llm.Verdict) verify.Result
}

// SetVerifier 注入核实器（app 装配时调用；nil 表示不核实）。
func (p *Pipeline) SetVerifier(v Verifier) {
	p.mu.Lock()
	p.verifier = v
	p.mu.Unlock()
}

func New(cfg *config.Config, st *store.Store, engine *rules.Engine,
	classifier llm.Classifier, sk *sink.Sink) *Pipeline {
	p := &Pipeline{
		Cfg:          cfg,
		Store:        st,
		Rules:        engine,
		LLM:          classifier,
		Sink:         sk,
		Log:          func(string, ...any) {},
		recent:       make(map[int64]model.Message),
		seenActivity: make(map[string]time.Time),
		lastFlush:    time.Now(),
	}
	p.seedActivityDedup()
	return p
}

// Ingest 入库并跑规则；返回 true 表示已被丢弃（群外消息在此直接拦下，不落盘）。
func (p *Pipeline) Ingest(msg model.Message) (bool, error) {
	// 白名单是存储门槛：监控列表之外的群消息不入库（红线「只监控群聊」的落点）。
	if !p.Rules.AllowsGroup(msg.GroupID) {
		return true, nil
	}
	session := ""
	if p.TrainSessionFor != nil {
		session = p.TrainSessionFor(msg)
	}
	rec := &store.Record{
		Uid:          msg.Uid,
		Source:       msg.Source,
		GroupID:      msg.GroupID,
		GroupName:    msg.GroupName,
		SenderID:     msg.SenderID,
		SenderName:   msg.SenderName,
		Text:         msg.Text,
		AtMe:         msg.AtMe,
		TrainSession: session,
		TS:           msg.TS,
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
	msg.TrainSession = session
	if p.OnIngest != nil {
		p.OnIngest(seq)
	}
	p.mu.Lock()
	p.rememberLocked(seq, msg)
	d := p.Rules.Evaluate(msg)
	if d.Action == "drop" {
		p.mu.Unlock()
		return true, p.Store.AppendVerdict(store.Verdict{
			Seq: seq, Importance: 1, Category: "rule:" + d.Rule, Reason: d.Reason,
			By: "rule", Mode: modeOf(session),
		})
	}
	p.buf = append(p.buf, msg)
	p.mu.Unlock()
	return false, nil
}

func modeOf(session string) string {
	if session != "" {
		return "train"
	}
	return ""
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
	profile := p.profileLocked()
	prev := p.contextLocked(batch)
	verifier := p.verifier
	p.mu.Unlock()
	if len(batch) == 0 {
		return nil
	}
	var (
		verdicts []llm.Verdict
		err      error
	)
	if cc, ok := p.LLM.(llm.ContextClassifier); ok && len(prev) > 0 {
		// 让模型看到同一发送者的较早消息，识别「同一活动拆成几条发」的碎片与黑话。
		verdicts, err = cc.ClassifyWithContext(ctx, profile, examples, batch, prev)
	} else {
		verdicts, err = p.LLM.Classify(ctx, profile, examples, batch)
	}
	if err != nil {
		p.Log("模型调用失败，本批降级进日报：%v", err)
		for _, m := range batch {
			v := store.Verdict{
				Seq: m.Seq, Importance: 2, Category: "模型异常",
				Reason: truncate(err.Error(), 40), By: "fallback", Mode: modeOf(m.TrainSession),
			}
			if m.TrainSession != "" {
				// 训练期：没真正判过的样本进待定，避免"模型没看"被当成"模型建议进日报"
				v.Uncertain = true
			}
			_ = p.Store.AppendVerdict(v)
		}
		return err
	}
	for i, m := range batch {
		v := verdicts[i]
		train := modeOf(m.TrainSession)
		if train != "" && (v.By == "off" || v.Category == "未判定") {
			v.Uncertain = true
		}
		imp := v.Importance
		if v.Uncertain && imp != 2 {
			// 拿不准一律封顶/托底为 2：用户裁决前进待定，绝不自动转发（防重复发送）
			imp = 2
		}
		if train == "" && !v.Uncertain {
			imp = p.activityPolicyImportance(imp, v)
		}
		sv := store.Verdict{
			Seq: m.Seq, Importance: imp, Category: v.Category,
			Reason: v.Reason, By: v.By, Mode: train,
			Uncertain: v.Uncertain, Confidence: v.Confidence,
			ActivityKind: v.ActivityKind, Effort: v.Effort, Fragment: v.Fragment,
		}
		// 跨批次去重先于联网核实：重复内容不应消耗搜索额度。
		dedupWindow := p.Cfg.ActivityDedupWindow()
		if imp >= 3 && train == "" && p.Cfg.ActivityEnabled() && dedupWindow > 0 {
			key := activityFingerprint(m.Text)
			if p.activitySeen(key, time.Now(), dedupWindow) {
				imp = 2
				sv.Importance = 2
				sv.Reason = appendReason(sv.Reason, "重复活动已在去重窗口内转发，本条进日报")
			}
		}
		// 转发前核实：可选、fail-open——任何失败都照常转发；只有「存疑」才降级。
		if imp >= 3 && train == "" && verifier != nil {
			vctx, cancel := context.WithTimeout(ctx, p.verifyGuardTimeout())
			res := verifier.Verify(vctx, m, v)
			cancel()
			sv.VerifyStatus, sv.VerifyNote = res.Status, res.Note
			if res.Status == "suspect" {
				imp = 2
				sv.Importance = 2
			} else if res.Status == "ok" && res.Note != "" {
				// 只在核实成功时把结论附进转发文本；额度/失败提示留在看板。
				v.VerifyNote = res.Note
			}
		}
		if err := p.Store.AppendVerdict(sv); err != nil {
			p.Log("写判定失败 seq=%d: %v", m.Seq, err)
		}
		if imp >= 3 && train == "" {
			sent, err := p.Sink.TryForward(ctx, m, v)
			if err != nil {
				p.Log("转发失败 seq=%d: %v", m.Seq, err)
			} else if sent {
				forwarded := sv
				forwarded.Forwarded = true
				if err := p.Store.AppendVerdict(forwarded); err != nil {
					p.Log("写转发标记失败 seq=%d: %v", m.Seq, err)
				}
				p.rememberForwardedActivity(m)
			}
		}
	}
	return nil
}

// contextLocked 为批内每条消息找同一发送者的较早消息（时间窗内、最多 2 条），
// 作为判定上下文。批内消息彼此已经可见，不重复注入。
func (p *Pipeline) contextLocked(batch []model.Message) map[int64][]model.Message {
	if !p.Cfg.ClusterEnabled() || len(batch) == 0 {
		return nil
	}
	window := int64(p.Cfg.Cluster.WindowSeconds)
	inBatch := make(map[int64]bool, len(batch))
	for _, m := range batch {
		inBatch[m.Seq] = true
	}
	prev := make(map[int64][]model.Message)
	for _, m := range batch {
		if m.SenderID == "" {
			continue
		}
		var ctxMsgs []model.Message
		for i := len(p.recentList) - 1; i >= 0 && len(ctxMsgs) < 2; i-- {
			seq := p.recentList[i]
			if seq >= m.Seq || inBatch[seq] {
				continue
			}
			rm, ok := p.recent[seq]
			if !ok || rm.GroupID != m.GroupID || rm.SenderID != m.SenderID {
				continue
			}
			if m.TS > 0 && rm.TS > 0 {
				diff := m.TS - rm.TS
				if diff < 0 || diff > window {
					continue
				}
			}
			ctxMsgs = append(ctxMsgs, rm)
		}
		// recentList 从旧到新倒着取，反转成时间顺序更好读
		for l, r := 0, len(ctxMsgs)-1; l < r; l, r = l+1, r-1 {
			ctxMsgs[l], ctxMsgs[r] = ctxMsgs[r], ctxMsgs[l]
		}
		if len(ctxMsgs) > 0 {
			prev[m.Seq] = ctxMsgs
		}
	}
	return prev
}

// activityPolicyImportance 落实用户的活动偏好：
//   - 直接领取 / 关键词搜索 / 简单预约（effort 非 high）→ 值得转发，2 可升级为 3；
//   - 日常签到、要花钱或很复杂的活动（complex_spend / effort=high）→ 最多进日报；
//   - 同一活动的碎片消息（fragment）不单独转发。
//
// 只在 live 且非 uncertain 的判定上调用，因此不会绕过「拿不准绝不自动转发」红线。
func (p *Pipeline) activityPolicyImportance(imp int, v llm.Verdict) int {
	if !p.Cfg.ActivityEnabled() {
		return imp
	}
	if v.Fragment {
		if imp > 2 {
			return 2
		}
		return imp
	}
	kind := v.ActivityKind
	simple := kind == "direct_claim" || kind == "keyword_search" || kind == "reservation"
	if simple && v.Effort != "high" {
		if imp == 2 && p.Cfg.ActivityPromoteEnabled() {
			return 3
		}
		return imp
	}
	if kind == "checkin" || kind == "complex_spend" || v.Effort == "high" {
		if imp > 2 {
			return 2
		}
		return imp
	}
	return imp
}

// verifyGuardTimeout 是核实钩子的硬上限（服务自身也有超时，这里是双保险）。
func (p *Pipeline) verifyGuardTimeout() time.Duration {
	t := p.Cfg.VerifyTimeout()
	if t <= 0 {
		t = 12 * time.Second
	}
	return t + 3*time.Second
}

func (p *Pipeline) profileLocked() string {
	base := p.profile
	if strings.TrimSpace(base) == "" {
		base = p.Cfg.LLM.InterestProfile
	}
	if len(p.hints) > 0 {
		base += "\n\n用户确认过的补充规则：\n- " + strings.Join(p.hints, "\n- ")
	}
	return base
}

func (p *Pipeline) examplesLocked() []llm.Example {
	var out []llm.Example
	seen := make(map[int64]bool)
	for i := len(p.labels) - 1; i >= 0 && len(out) < p.Cfg.LLM.MaxExamples; i-- {
		l := p.labels[i]
		if seen[l.Seq] {
			continue
		}
		seen[l.Seq] = true
		if l.ResolvedLane() == "defer" {
			continue // 「拿不准」不是判定样本，不能拿去教模型
		}
		msg, ok := p.recent[l.Seq]
		if !ok {
			continue
		}
		out = append(out, llm.Example{Text: msg.Text, Label: exampleLabel(l), Note: l.Note})
	}
	for _, ex := range p.analysisEx {
		if len(out) >= p.Cfg.LLM.MaxExamples {
			break
		}
		out = append(out, ex)
	}
	return out
}

func exampleLabel(l store.LabelRecord) string {
	if l.Label != "" {
		return l.Label
	}
	switch l.ResolvedLane() {
	case "forward":
		return "重要"
	case "digest":
		return "进日报"
	case "ignore":
		return "不重要"
	}
	return "不重要"
}

// LoadLabels 恢复启动前的历史标注（few-shot 重启不丢）。
func (p *Pipeline) LoadLabels(labels []store.LabelRecord) {
	p.mu.Lock()
	p.labels = append([]store.LabelRecord(nil), labels...)
	p.mu.Unlock()
}

// LoadHistory 恢复最近消息窗口（让历史标注能找回原文）。
func (p *Pipeline) LoadHistory(records []store.Record) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, r := range records {
		p.rememberLocked(r.Seq, model.Message{
			Seq: r.Seq, Source: r.Source, GroupID: r.GroupID, GroupName: r.GroupName,
			SenderID: r.SenderID, SenderName: r.SenderName, Text: r.Text, AtMe: r.AtMe, TS: r.TS,
		})
	}
}

// AddReview 记录一条人工裁决（命令/WebUI 共用入口）。
func (p *Pipeline) AddReview(l store.LabelRecord) error {
	if l.TS == 0 {
		l.TS = time.Now().Unix()
	}
	if err := p.Store.AppendReview(l); err != nil {
		return err
	}
	p.mu.Lock()
	p.labels = append(p.labels, l)
	p.mu.Unlock()
	return nil
}

// AddRuleRecord 持久化一条规则并热应用。
func (p *Pipeline) AddRuleRecord(r store.RuleRecord) error {
	if r.TS == 0 {
		r.TS = time.Now().Unix()
	}
	if err := p.Store.AppendRuleRecord(r); err != nil {
		return err
	}
	return p.ReloadDynamicRules()
}

// ReloadDynamicRules 从 store 的规则折叠集重建引擎动态规则与提示词 hint。
func (p *Pipeline) ReloadDynamicRules() error {
	cur := p.Store.RulesCurrent()
	var dyn []rules.DynamicRule
	var hints []string
	for _, r := range cur {
		if r.Disabled {
			continue
		}
		switch r.Kind {
		case "drop", "keep":
			if r.Pattern != "" {
				dyn = append(dyn, rules.DynamicRule{Kind: r.Kind, Pattern: r.Pattern})
			}
		case "hint":
			if h := hintText(r); h != "" {
				hints = append(hints, h)
			}
		}
	}
	if err := p.Rules.SetDynamic(dyn); err != nil {
		return err
	}
	p.mu.Lock()
	p.hints = hints
	p.mu.Unlock()
	return nil
}

func hintText(r store.RuleRecord) string {
	var parts []string
	if r.Title != "" {
		parts = append(parts, r.Title)
	}
	if r.Description != "" {
		parts = append(parts, r.Description)
	}
	if r.Condition != "" {
		parts = append(parts, "条件："+r.Condition)
	}
	if r.Exception != "" {
		parts = append(parts, "例外："+r.Exception)
	}
	return strings.Join(parts, "；")
}

// SetProfile 热更新个性化画像（接受分析产物时调用）。
func (p *Pipeline) SetProfile(text string) {
	p.mu.Lock()
	p.profile = strings.TrimSpace(text)
	p.mu.Unlock()
}

// Profile 返回当前生效画像（含 hint 之外的基础正文）。
func (p *Pipeline) Profile() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if strings.TrimSpace(p.profile) != "" {
		return p.profile
	}
	return p.Cfg.LLM.InterestProfile
}

// SetHints 直接设置提示规则（一般由 ReloadDynamicRules 维护）。
func (p *Pipeline) SetHints(hints []string) {
	p.mu.Lock()
	p.hints = append([]string(nil), hints...)
	p.mu.Unlock()
}

// SetAnalysisExamples 注入分析提炼的参考例子（排在人工标注之后）。
func (p *Pipeline) SetAnalysisExamples(ex []llm.Example) {
	p.mu.Lock()
	p.analysisEx = append([]llm.Example(nil), ex...)
	p.mu.Unlock()
}

// HandleCommand 处理主号在目标群内发送的命令，返回回复文本。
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
		l := store.LabelRecord{Seq: seq, By: "command"}
		if parts[0] == "重要" {
			l.Label, l.Lane, l.Importance = "重要", "forward", 3
		} else {
			l.Label, l.Lane, l.Importance = "不重要", "ignore", 1
		}
		if err := p.AddReview(l); err != nil {
			return fmt.Sprintf("记录失败：%v", err)
		}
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
		if _, err := regexp.Compile(pattern); err != nil {
			return fmt.Sprintf("规则无效：%v", err)
		}
		if err := p.AddRuleRecord(store.RuleRecord{Kind: kind, Pattern: pattern, Source: "command"}); err != nil {
			return fmt.Sprintf("规则保存失败：%v", err)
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

// DigestText 生成一份日报文本（训练数据与拿不准的消息单独分区）。
func (p *Pipeline) DigestText(hours int) string {
	since := time.Now().Add(-time.Duration(hours) * time.Hour).Unix()
	records, bySeq := p.Store.Snapshot()
	counts := map[string]int{"total": 0, "immediate": 0, "digest": 0, "ignored": 0}
	var digest []store.Record
	var activities []store.Record
	var uncertain []store.Record
	for _, r := range records {
		// 只统计/展示当前监控白名单内的群：群从白名单移除后，
		// 它留在库里的历史判定也不能再出现在日报或外发文本里。
		if p.Rules != nil && !p.Rules.AllowsGroup(r.GroupID) {
			continue
		}
		if r.TS < since {
			continue
		}
		v := bySeq[r.Seq]
		if v.Mode == "train" {
			continue // 训练数据不污染生产日报与统计
		}
		counts["total"]++
		switch {
		case v.Importance >= 3:
			counts["immediate"]++
			// 被限流挡下没转发成功的 3 也必须进日报，否则超限后这些消息就看不见了
			digest = append(digest, r)
		case v.Importance == 2 && v.Uncertain:
			uncertain = append(uncertain, r)
		case v.Importance == 2 && isCheckinOrSpend(v.ActivityKind):
			counts["digest"]++
			activities = append(activities, r)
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
	if len(uncertain) > 0 {
		lines = append(lines, fmt.Sprintf("拿不准 %d 条（在管理面板「看板」页处理）：", len(uncertain)))
		n := len(uncertain)
		if n > 10 {
			n = 10
		}
		for _, r := range uncertain[:n] {
			lines = append(lines, fmt.Sprintf("· [%d] %s | %s：%s", r.Seq, groupOf(r), senderOf(r), truncate(r.Text, 60)))
		}
		if len(uncertain) > n {
			lines = append(lines, fmt.Sprintf("· 还有 %d 条未列出", len(uncertain)-n))
		}
	}
	if len(digest) == 0 && len(activities) == 0 {
		return strings.Join(append(lines, "本时段没有中等重要度的消息。", "在目标群发「帮助」查看命令"), "\n")
	}
	if len(activities) > 0 {
		start := len(activities) - 10
		if start < 0 {
			start = 0
		}
		lines = append(lines, "签到 / 花钱活动（最近 10 条）：")
		lines = appendDigestEntries(lines, activities[start:], bySeq)
	}
	if len(digest) > 0 {
		start := len(digest) - 20
		if start < 0 {
			start = 0
		}
		lines = append(lines, "本次日报（最近 20 条）：")
		lines = appendDigestEntries(lines, digest[start:], bySeq)
	}
	lines = append(lines, "纠正方式：在目标群发「重要 编号」/「垃圾 编号」")
	return strings.Join(lines, "\n")
}

func isCheckinOrSpend(kind string) bool {
	return kind == "checkin" || kind == "complex_spend"
}

func appendDigestEntries(lines []string, records []store.Record,
	bySeq map[int64]store.Verdict) []string {
	for _, r := range records {
		v := bySeq[r.Seq]
		lines = append(lines, fmt.Sprintf("- [%d] %s | %s：%s（%s）",
			r.Seq, groupOf(r), senderOf(r), truncate(r.Text, 60), v.Reason))
	}
	return lines
}

func groupOf(r store.Record) string {
	if r.GroupName != "" {
		return r.GroupName
	}
	return r.GroupID
}

var activityURLRe = regexp.MustCompile(`https?://\S+`)

// activityFingerprint 优先使用 URL；没有 URL 时压缩空白和标点后比较。
// 这是有意保守的指纹：能拦明显重复，不尝试做语义相似度。
func activityFingerprint(text string) string {
	if raw := activityURLRe.FindString(text); raw != "" {
		return normalizeActivityURL(raw)
	}
	var b strings.Builder
	for _, r := range strings.ToLower(text) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return truncateRunes(b.String(), 160)
}

func normalizeActivityURL(raw string) string {
	raw = strings.TrimRight(raw, `.,;，。！？)】》"'`)
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return raw
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	u.Fragment = ""
	if u.Path == "/" {
		u.Path = ""
	}
	return u.String()
}

// seedActivityDedup 从历史“已成功外发”的重要判定恢复跨批次去重。
// 旧版本没有 Forwarded 标记，重启后第一轮仍可能重复，属升级边界。
func (p *Pipeline) seedActivityDedup() {
	window := p.Cfg.ActivityDedupWindow()
	if window <= 0 || !p.Cfg.ActivityEnabled() {
		return
	}
	records, verdicts := p.Store.Snapshot()
	cutoff := time.Now().Add(-window)
	for _, r := range records {
		v := verdicts[r.Seq]
		if !v.Forwarded || v.Importance < 3 || v.Uncertain || v.Mode != "" || r.TS == 0 {
			continue
		}
		at := time.Unix(r.TS, 0)
		if at.Before(cutoff) {
			continue
		}
		p.seenActivity[activityFingerprint(r.Text)] = at
	}
}

func (p *Pipeline) activitySeen(key string, now time.Time, ttl time.Duration) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pruneActivityLocked(now, ttl)
	_, ok := p.seenActivity[key]
	return ok
}

func (p *Pipeline) rememberForwardedActivity(msg model.Message) {
	window := p.Cfg.ActivityDedupWindow()
	if window <= 0 || !p.Cfg.ActivityEnabled() {
		return
	}
	now := time.Now()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.seenActivity[activityFingerprint(msg.Text)] = now
	p.pruneActivityLocked(now, window)
}

func (p *Pipeline) pruneActivityLocked(now time.Time, ttl time.Duration) {
	cutoff := now.Add(-ttl)
	for key, at := range p.seenActivity {
		if at.Before(cutoff) {
			delete(p.seenActivity, key)
		}
	}
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func appendReason(reason, note string) string {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return note
	}
	return reason + "；" + note
}

func senderOf(r store.Record) string {
	if r.SenderName != "" {
		return r.SenderName
	}
	return r.SenderID
}

func helpText() string {
	return `可用命令（在唯一目标群内由主号发送）：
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
