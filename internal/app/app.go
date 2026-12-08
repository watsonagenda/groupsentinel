// Package app 负责装配各模块并驱动运行。
package app

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/watsonagenda/groupsentinel/internal/config"
	"github.com/watsonagenda/groupsentinel/internal/llm"
	"github.com/watsonagenda/groupsentinel/internal/model"
	"github.com/watsonagenda/groupsentinel/internal/onebot"
	"github.com/watsonagenda/groupsentinel/internal/pipeline"
	"github.com/watsonagenda/groupsentinel/internal/rules"
	"github.com/watsonagenda/groupsentinel/internal/sink"
	"github.com/watsonagenda/groupsentinel/internal/store"
	"github.com/watsonagenda/groupsentinel/internal/train"
)

// Run 启动常驻服务，阻塞到收到中断信号。
func Run(cfgPath string) error {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	st, err := store.Open(cfg.Storage.Path)
	if err != nil {
		return err
	}
	defer st.Close()

	engine, err := rules.New(cfg.Rules.GroupAllowlist, cfg.Rules.DropPatterns, cfg.Rules.KeepPatterns,
		cfg.Rules.SenderBlacklist, cfg.Rules.SenderWhitelist)
	if err != nil {
		return err
	}
	var classifier llm.Classifier
	if cfg.LLM.Provider == "off" {
		classifier = llm.Off{}
	} else {
		classifier = llm.NewClient(cfg.LLM.BaseURL, cfg.LLM.APIKey, cfg.LLM.Model, cfg.LLMTimeout())
	}

	server := onebot.New(cfg.Source.AccessToken, cfg.Account.MasterQQ)
	server.OnlyGroup = cfg.Sink.GroupID // 单目的地硬约束：所有外发只允许进入这个群
	server.Log = log.Printf

	sk := &sink.Sink{
		GroupID:    cfg.Sink.GroupID,
		DryRun:     cfg.Sink.DryRun,
		MaxPerHour: cfg.Sink.MaxPerHour,
		DailyCap:   cfg.Sink.DailyCap,
		Sender:     server,
		Log:        log.Printf,
	}

	pl := pipeline.New(cfg, st, engine, classifier, sk)
	pl.Log = log.Printf
	pl.ExtraStatus = func() string {
		if dropped := server.Dropped(); dropped > 0 {
			return fmt.Sprintf("协议端队列满丢弃 %d 条（可调大或扩容）", dropped)
		}
		return ""
	}
	// 恢复历史标注与消息窗口：few-shot 与规则重启后不应丢失
	if labels, lerr := st.Labels(); lerr == nil {
		pl.LoadLabels(labels)
	}
	pl.LoadHistory(st.RecentMessages(5000))
	if prof, ok, _ := st.LoadProfile(); ok && strings.TrimSpace(prof) != "" {
		pl.SetProfile(prof)
	}
	if err := pl.ReloadDynamicRules(); err != nil {
		log.Printf("动态规则加载失败：%v", err)
	}

	// 采样训练：会话状态机 + 入库打标 + 到量/超时自动结束
	tm := train.NewManager(st, cfg.Train)
	pl.TrainSessionFor = func(model.Message) string { return tm.ActiveSessionID() }
	pl.OnIngest = func(int64) { tm.NoteIngest() }

	if cfg.Sink.DryRun {
		log.Printf("演练模式：判定结果只记录不外发；确认后把 sink.dry_run 改为 false 才真正转发")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		if err := server.ListenAndServe(cfg.Source.Host, cfg.Source.Port); err != nil {
			log.Printf("OneBot 服务退出：%v", err)
			stop()
		}
	}()

	go consume(ctx, cfg, server, pl)
	go flushLoop(ctx, pl)
	go digestLoop(ctx, cfg, pl, server)
	go trainTick(ctx, tm)

	<-ctx.Done()
	log.Printf("收到退出信号，正在收尾")
	return nil
}

func consume(ctx context.Context, cfg *config.Config, server *onebot.Server, pl *pipeline.Pipeline) {
	for {
		select {
		case <-ctx.Done():
			return
		case msg := <-server.Messages:
			// 群名只在每个群的首次消息时查一次（带短超时），失败就退回群号显示
			if msg.GroupName == "" && msg.GroupID != "" {
				nameCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
				msg.GroupName = server.GroupName(nameCtx, msg.GroupID)
				cancel()
			}
			if _, err := pl.Ingest(msg); err != nil {
				log.Printf("入库失败：%v", err)
			}
		case cmd := <-server.Commands:
			if strings.HasPrefix(cmd, "群列表") {
				groups, err := server.GroupList(ctx)
				reply := "拉取群列表失败：" + err.Error()
				if err == nil {
					lines := make([]string, 0, len(groups))
					for _, g := range groups {
						lines = append(lines, g.ID+" | "+g.Name)
					}
					reply = "账号所在的群（把要监控的群号填进 rules.group_allowlist 后重启）：\n" +
						strings.Join(lines, "\n")
				}
				sendToSink(ctx, cfg, server, reply)
				continue
			}
			reply := pl.HandleCommand(cmd)
			if reply == "" {
				continue
			}
			sendToSink(ctx, cfg, server, reply)
		}
	}
}

// sendToSink 把命令回复/日报等运营文本发到唯一目标群；演练模式只写日志。
// 红线：群哨没有任何私聊出口，所有外发都经过 SendGroupText 的单群校验。
func sendToSink(ctx context.Context, cfg *config.Config, server *onebot.Server, text string) {
	if cfg.Sink.DryRun {
		log.Printf("[演练] 本应发往群 %s：%s", cfg.Sink.GroupID, text)
		return
	}
	if err := server.SendGroupText(ctx, cfg.Sink.GroupID, text); err != nil {
		log.Printf("发送到目标群失败：%v", err)
	}
}

// trainTick 每 30 秒检查采样会话是否到时间（条数由 OnIngest 实时计数）。
func trainTick(ctx context.Context, tm *train.Manager) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			tm.Tick(now)
		}
	}
}

func flushLoop(ctx context.Context, pl *pipeline.Pipeline) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := pl.MaybeFlush(ctx); err != nil {
				log.Printf("批量判定失败：%v", err)
			}
		}
	}
}

func digestLoop(ctx context.Context, cfg *config.Config, pl *pipeline.Pipeline, server *onebot.Server) {
	hour, minute, ok := parseClock(cfg.Digest.Time)
	if !ok {
		log.Printf("digest.time 无效，日报推送已停用：%s", cfg.Digest.Time)
		return
	}
	lastDay := ""
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(30 * time.Second):
		}
		now := time.Now()
		stamp := now.Format("2006-01-02")
		if shouldFireDigest(now, hour, minute, lastDay) {
			lastDay = stamp
			text := pl.DigestText(cfg.Digest.Hours)
			sendToSink(ctx, cfg, server, "【群哨日报】\n"+text)
		}
	}
}

func parseClock(s string) (int, int, bool) {
	parts := strings.SplitN(strings.TrimSpace(s), ":", 2)
	if len(parts) != 2 {
		return 0, 0, false
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, false
	}
	return h, m, true
}

// shouldFireDigest 决定这一刻是否该发日报：到了设定时刻且今天还没发过。
// 抽成纯函数是为了能对时间边界做测试。
func shouldFireDigest(now time.Time, hour, minute int, lastDay string) bool {
	if now.Hour() != hour || now.Minute() != minute {
		return false
	}
	return lastDay != now.Format("2006-01-02")
}
