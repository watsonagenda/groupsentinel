// Package app 负责装配各模块并驱动运行。
package app

import (
	"context"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/watsonagenda/groupsentinel/internal/analyze"
	"github.com/watsonagenda/groupsentinel/internal/config"
	"github.com/watsonagenda/groupsentinel/internal/llm"
	"github.com/watsonagenda/groupsentinel/internal/model"
	"github.com/watsonagenda/groupsentinel/internal/onebot"
	"github.com/watsonagenda/groupsentinel/internal/pipeline"
	"github.com/watsonagenda/groupsentinel/internal/rules"
	"github.com/watsonagenda/groupsentinel/internal/sink"
	"github.com/watsonagenda/groupsentinel/internal/store"
	"github.com/watsonagenda/groupsentinel/internal/train"
	"github.com/watsonagenda/groupsentinel/internal/webui"
)

// version 是管理面板展示的版本号；发版时随 tag 更新。
const version = "0.2.5"

// Run 启动常驻服务，阻塞到收到中断信号。
func Run(cfgPath string) error { return run(cfgPath, false) }

// RunWebUI 启动常驻服务并强制打开管理面板（qunshao webui 的入口）：
// 首次配置可以缺失项容忍，登录后在面板里补齐。
func RunWebUI(cfgPath string) error { return run(cfgPath, true) }

func run(cfgPath string, forceWebUI bool) error {
	var (
		cfg *config.Config
		err error
	)
	if forceWebUI {
		var missing []string
		cfg, missing, err = config.LoadForSetup(cfgPath)
		if err != nil {
			return err
		}
		for _, m := range missing {
			log.Printf("提示：%s 尚未配置，可先在管理面板里完成", m)
		}
		enabled := true
		cfg.WebUI.Enabled = &enabled
	} else {
		cfg, err = config.Load(cfgPath)
		if err != nil {
			return err
		}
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
	var classifier llm.Classifier = llm.Off{}
	var analyzer llm.Analyzer = llm.OffAnalyzer{}
	if cfg.LLM.Provider != "off" {
		client := llm.NewClientWithTimeouts(cfg.LLM.BaseURL, cfg.LLM.APIKey, cfg.LLM.Model,
			cfg.LLMTimeout(), cfg.AnalyzeTimeout())
		classifier = client
		analyzer = client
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

	an := analyze.New(st, analyzer, cfg)

	// 管理面板：默认只监听 127.0.0.1；失败不影响核心转发
	var ws *webui.Server
	if cfg.WebUIEnabled() {
		if panel, werr := webui.New(webui.Options{
			CfgPath:   cfgPath,
			Cfg:       cfg,
			Store:     st,
			Pipeline:  pl,
			Train:     tm,
			Analyze:   an,
			Analyzer:  analyzer,
			Groups:    groupSource{srv: server},
			Connected: server.Connected,
			Dropped:   server.Dropped,
			Version:   version,
			StartedAt: time.Now(),
		}); werr != nil {
			log.Printf("管理面板初始化失败（核心转发不受影响）：%v", werr)
		} else {
			ws = panel
			go func() {
				if err := panel.ListenAndServe(); err != nil {
					log.Printf("管理面板退出（核心转发不受影响）：%v", err)
				}
			}()
			log.Printf("管理面板：%s（登录令牌在 %s）", panel.URL(), webui.TokenPath(st.Dir()))
			if forceWebUI {
				if tok, terr := webui.LoadOrCreateToken(st.Dir()); terr == nil {
					u := panel.URL() + "#token=" + url.QueryEscape(tok)
					fmt.Println("管理面板：" + u)
					go func() {
						time.Sleep(400 * time.Millisecond)
						openBrowser(u)
					}()
				}
			}
		}
	}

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
	if ws != nil {
		sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = ws.Shutdown(sctx)
		cancel()
	}
	// 把缓冲里剩余的判定跑完（训练数据不会因此外发）
	fctx, fcancel := context.WithTimeout(context.Background(), 5*time.Second)
	if err := pl.Flush(fctx); err != nil {
		log.Printf("收尾判定失败：%v", err)
	}
	fcancel()
	return nil
}

// groupSource 是 webui.GroupSource 的窄适配层：只暴露查群名/群列表，不暴露发送。
type groupSource struct{ srv *onebot.Server }

func (g groupSource) GroupNames(ctx context.Context, ids []string) map[string]string {
	out := make(map[string]string, len(ids))
	for _, id := range ids {
		if name := g.srv.GroupName(ctx, id); name != "" {
			out[id] = name
		}
	}
	return out
}

func (g groupSource) GroupList(ctx context.Context) ([]webui.GroupRef, error) {
	gs, err := g.srv.GroupList(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]webui.GroupRef, 0, len(gs))
	for _, gr := range gs {
		out = append(out, webui.GroupRef{ID: gr.ID, Name: gr.Name})
	}
	return out, nil
}

// openBrowser 尝试在桌面环境打开面板地址（失败静默，URL 已打印）。
func openBrowser(u string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", u)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	default:
		cmd = exec.Command("xdg-open", u)
	}
	_ = cmd.Start()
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
				// 只回当前监控白名单本身（定向监测的又一道口子）：
				// 群里永远看不到账号所在的全部群，配置请到本地面板里改。
				lines := make([]string, 0, len(cfg.Rules.GroupAllowlist))
				for _, id := range cfg.Rules.GroupAllowlist {
					nameCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
					name := server.GroupName(nameCtx, id)
					cancel()
					if name == "" {
						name = "（群名未知）"
					}
					lines = append(lines, id+" | "+name)
				}
				reply := "当前监控的群（rules.group_allowlist）：\n" + strings.Join(lines, "\n")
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
