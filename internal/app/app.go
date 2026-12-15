// Package app 负责装配各模块并驱动运行。
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/watsonagenda/groupsentinel/internal/analyze"
	"github.com/watsonagenda/groupsentinel/internal/config"
	"github.com/watsonagenda/groupsentinel/internal/desktop"
	"github.com/watsonagenda/groupsentinel/internal/llm"
	"github.com/watsonagenda/groupsentinel/internal/model"
	"github.com/watsonagenda/groupsentinel/internal/onebot"
	"github.com/watsonagenda/groupsentinel/internal/pipeline"
	"github.com/watsonagenda/groupsentinel/internal/rules"
	"github.com/watsonagenda/groupsentinel/internal/sink"
	"github.com/watsonagenda/groupsentinel/internal/store"
	"github.com/watsonagenda/groupsentinel/internal/supervisor"
	"github.com/watsonagenda/groupsentinel/internal/train"
	"github.com/watsonagenda/groupsentinel/internal/verify"
	"github.com/watsonagenda/groupsentinel/internal/webui"
)

// version 是管理面板展示的版本号；发版时随 tag 更新。
const version = "0.6.0"

// HandshakeAPI 是握手行的协议版本；字段增格时升版，别改含义。
const HandshakeAPI = 1

// panelHandshake 是引擎向宿主壳宣告「面板已就绪」的一行 JSON。
// 铁律：令牌只给文件路径，绝不内联令牌本体——令牌不进日志、URL 或进程参数。
type panelHandshake struct {
	PID        int    `json:"pid"`
	PanelURL   string `json:"panel_url"`
	TokenPath  string `json:"token_path"`
	ConfigPath string `json:"config_path"`
	Version    string `json:"version"`
	API        int    `json:"api"`
}

// emitHandshake 向 stdout 打印单行握手 JSON，供宿主壳解析。
// 只在宿主模式（runOpts.managed）下调用；普通命令行启动保持原有输出不变。
func emitHandshake(u string, tokenPath string, cfgPath string) error {
	h := panelHandshake{
		PID:        os.Getpid(),
		PanelURL:   u,
		TokenPath:  tokenPath,
		ConfigPath: cfgPath,
		Version:    Version(),
		API:        HandshakeAPI,
	}
	b, err := json.Marshal(h)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(os.Stdout, string(b))
	return err
}

// parentPidAlive 报告 pid 是否是一个活着的进程。pid<=0 一律视为不成立。
func parentPidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// parentPidFromEnv 读取宿主壳传入的父进程 pid（Swift 用 Process 拉起引擎时设置）。
// 未设置或非法都返回 0，表示「不处于被托管模式」。
func parentPidFromEnv() int {
	raw := strings.TrimSpace(os.Getenv("QUNSHAO_PARENT_PID"))
	if raw == "" {
		return 0
	}
	pid, err := strconv.Atoi(raw)
	if err != nil || pid <= 0 {
		return 0
	}
	return pid
}

// watchParent 周期性检查父进程是否还活着；父进程消失（例如壳被强杀、
// pid 被系统复用为 1）时返回，让调用方走完整收尾。parentPid<=0 时立即返回。
func watchParent(ctx context.Context, parentPid int, interval time.Duration, logf func(string, ...any)) {
	if parentPid <= 0 || interval <= 0 {
		return
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if parentPidAlive(parentPid) {
					continue
				}
				logf("父进程（%d）已退出，引擎随之收尾退出（防止残留孤儿进程）", parentPid)
				return
			}
		}
	}()
}

// Version 返回当前版本号（面板、日志共用）。
func Version() string { return version }

// runOpts 是各种启动方式的差异开关。
type runOpts struct {
	forceWebUI bool             // 容忍未配置项，强制打开管理面板
	appMode    bool             // 「一个软件」模式：代管伴随进程，开关即整条链路
	gui        bool             // 桌面窗口模式（不自动开浏览器，由窗口承载面板）
	onPanel    func(url string) // 面板就绪时回调（GUI 用来拿带令牌的地址）

	// managed 表示「宿主壳拉起」模式（Swift 壳用 Process 启动引擎）：
	//   - 不自动打开浏览器（宿主自己渲染界面，弹 Safari 会干扰用户）
	//   - 面板就绪后向 stdout 打印一行握手 JSON；宿主据此连接
	//   - 监听 QUNSHAO_PARENT_PID：父进程消失就随它一起收尾，避免孤儿进程
	managed    bool             // 宿主壳拉起模式：不弹浏览器、打印握手 JSON、父进程退出即收尾
}

// ParentWatchInterval 是父进程存活性检查间隔。壳被强杀时最迟这么久就能发现。
const ParentWatchInterval = 2 * time.Second

// Run 启动常驻服务，阻塞到收到中断信号。
func Run(cfgPath string) error { return runCtx(context.Background(), cfgPath, runOpts{}) }

// RunWebUI 启动常驻服务并强制打开管理面板（qunshao webui 的入口）：
// 首次配置可以缺失项容忍，登录后在面板里补齐。
func RunWebUI(cfgPath string) error {
	return runCtx(context.Background(), cfgPath, runOpts{forceWebUI: true})
}

// RunManaged 由宿主壳（macOS Swift 版）调用：不弹浏览器、打印握手 JSON、
// 并在父进程消失时随之收尾退出。
func RunManaged(cfgPath string) error {
	return runCtx(context.Background(), cfgPath, runOpts{
		forceWebUI: true,
		appMode:    true,
		managed:    true,
	})
}

// RunApp 启动「一个软件」模式：群哨 + 伴随进程（协议端、模型代理）一起受管。
// 打开 = 全链运行并在断链时自动补起；退出 = 全部停止，不留后台进程。
func RunApp(cfgPath string) error {
	return runCtx(context.Background(), cfgPath, runOpts{forceWebUI: true, appMode: true})
}

// RunAppGUI 启动「一个软件」模式并把管理面板装进原生窗口（仅 GUI 构建可用）。
// 关闭窗口或 ⌘Q 都会触发同一套优雅退出（停止伴随进程、零残留）。
func RunAppGUI(cfgPath string) error {
	if !desktop.Available() {
		return errors.New("当前版本不含桌面窗口（命令行构建）：请下载 macOS 的「群哨.app」，或改用 qunshao app 在浏览器里使用面板")
	}
	runtime.LockOSThread() // macOS 的窗口与事件循环必须跑在主线程
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ready := make(chan string, 1)
	finished := make(chan struct{})
	var runErr error
	go func() {
		runErr = runCtx(ctx, cfgPath, runOpts{
			forceWebUI: true,
			appMode:    true,
			gui:        true,
			onPanel: func(u string) {
				// 面板监听是在独立 goroutine 里建立的：等它真正可连再开窗口，
				// 否则第一屏会是「连接被拒」。
				go func() {
					waitPanelReady(u, 5*time.Second)
					select {
					case ready <- u:
					default:
					}
				}()
			},
		})
		close(finished)
	}()

	var panelURL string
	select {
	case panelURL = <-ready:
	case <-finished:
		return runErr
	case <-time.After(20 * time.Second):
		cancel()
		return errors.New("启动超时：20 秒内管理面板没有就绪，详见 app-console.log")
	}

	termOnce := sync.Once{}
	werr := desktop.Run(panelURL, desktop.Options{
		Title: "群哨 GroupSentinel",
		OnTerminate: func() {
			// Dock 右键退出 / ⌘Q：系统终止不会等我们，先同步把核心收尾做完。
			termOnce.Do(cancel)
			select {
			case <-finished:
			case <-time.After(8 * time.Second):
			}
		},
	})
	cancel()
	if werr != nil {
		<-finished
		return werr
	}
	select {
	case <-finished:
		return runErr
	case <-time.After(10 * time.Second):
		return errors.New("窗口已关闭，但后台收尾超过 10 秒；请查看 app-console.log")
	}
}

// waitPanelReady 轮询管理面板地址直到可连接（任何 HTTP 响应都算就绪），
// 超时也返回——让窗口自己展示错误页，比白屏等待更有信息量。
func waitPanelReady(u string, timeout time.Duration) {
	client := &http.Client{Timeout: 500 * time.Millisecond}
	deadline := time.Now().Add(timeout)
	for {
		resp, err := client.Get(u)
		if err == nil {
			resp.Body.Close()
			return
		}
		if time.Now().After(deadline) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// RunAppCleanup 只清理上一次异常退出遗留的伴随进程，然后退出
// （qunshao app --cleanup）。
func RunAppCleanup(cfgPath string) error {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	statePath := filepath.Join(cfg.Storage.Path, "app_state.json")
	pidPath := filepath.Join(cfg.Storage.Path, "app.pid")
	killed, err := supervisor.CleanupStale(statePath, pidPath, log.Printf)
	if err != nil {
		if errors.Is(err, supervisor.ErrAlreadyRunning) {
			return errors.New("群哨 app 正在运行中，无需清理；请先退出它")
		}
		return err
	}
	fmt.Printf("清理完成：结束了 %d 个残留进程\n", killed)
	return nil
}

func runCtx(base context.Context, cfgPath string, opt runOpts) error {
	forceWebUI := opt.forceWebUI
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
	// 「一个软件」模式：先清理上一次异常退出遗留的伴随进程，再装配监督器。
	var (
		sup        *supervisor.Supervisor
		statePath  string
		companions []supervisor.Companion
	)
	if opt.appMode {
		statePath = filepath.Join(cfg.Storage.Path, "app_state.json")
		pidPath := filepath.Join(cfg.Storage.Path, "app.pid")
		killed, cerr := supervisor.CleanupStale(statePath, pidPath, log.Printf)
		if cerr != nil {
			if errors.Is(cerr, supervisor.ErrAlreadyRunning) {
				return errors.New("群哨 app 已在运行（同一份数据目录），无需重复启动")
			}
			log.Printf("[app] 残留清理失败（继续启动）：%v", cerr)
		} else if killed > 0 {
			log.Printf("[app] 已清理上一轮残留进程 %d 个", killed)
		}
		companions, err = appCompanions(cfg, cfgPath)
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

	// 转发前核实（可选）：搜索 + 判定。判定默用主模型，可配 verify.llm 用便宜的第二个模型。
	var verifier *verify.Service
	if cfg.VerifyEnabled() {
		searcher, verr := verify.NewSearcher(cfg.Verify.Search.Provider, cfg.Verify.Search.Endpoint,
			cfg.Verify.Search.APIKey, cfg.VerifyTimeout())
		if verr != nil {
			return verr
		}
		var judge verify.Judge
		if vl := cfg.Verify.LLM; vl != nil {
			judge = llm.NewClientWithTimeouts(vl.BaseURL, vl.APIKey, vl.Model,
				time.Duration(vl.TimeoutSeconds)*time.Second, time.Duration(vl.TimeoutSeconds)*time.Second)
		} else if c, ok := classifier.(*llm.Client); ok {
			judge = c
		} else {
			return errors.New("verify.enabled 需要可用的分类模型（或单独配置 verify.llm）")
		}
		var linkChecker verify.LinkChecker
		if cfg.LinkCheckEnabled() {
			linkChecker = verify.NewLinkChecker(verify.Options{
				Timeout:    time.Duration(cfg.Verify.LinkCheck.TimeoutSeconds) * time.Second,
				MaxPerHour: cfg.Verify.LinkCheck.MaxPerHour,
				DailyCap:   cfg.Verify.LinkCheck.DailyCap,
				Log:        log.Printf,
			})
		}
		verifier = verify.New(verify.Options{
			Searcher:   searcher,
			Judge:      judge,
			LinkChecker: linkChecker,
			MaxPerHour: cfg.Verify.MaxPerHour,
			DailyCap:   cfg.Verify.DailyCap,
			Timeout:    cfg.VerifyTimeout(),
			MaxResults: cfg.Verify.MaxResults,
			Log:        log.Printf,
		})
		if cfg.LinkCheckEnabled() {
			log.Printf("[verify] 链接可达性检查已启用（每小时最多 %d 次）；链接主机将收到 HEAD 请求",
				cfg.Verify.LinkCheck.MaxPerHour)
		}
		log.Printf("[verify] 转发前核实已启用（%s，每小时最多 %d 次）；消息关键词会发送到搜索服务",
			cfg.Verify.Search.Provider, cfg.Verify.MaxPerHour)
	}

	server := onebot.New(cfg.Source.AccessToken, cfg.Account.MasterQQ)
	server.OnlyGroup = cfg.Sink.GroupID // 单目的地硬约束：所有外发只允许进入这个群
	server.GuardTemplateOnlyGroup = config.IsTemplateGroupID(cfg.Sink.GroupID)
	server.Log = log.Printf

	if opt.appMode {
		sup = supervisor.New(supervisor.Options{
			Companions: companions,
			Policy: supervisor.Policy{
				Window:      time.Duration(cfg.App.Restart.WindowMinutes) * time.Minute,
				MaxRestarts: cfg.App.Restart.MaxRestarts,
				MinBackoff:  time.Duration(cfg.App.Restart.MinBackoffSeconds) * time.Second,
				MaxBackoff:  time.Duration(cfg.App.Restart.MaxBackoffSeconds) * time.Second,
			},
			StatePath:         statePath,
			PIDPath:           filepath.Join(cfg.Storage.Path, "app.pid"),
			Log:               log.Printf,
			ProtocolConnected: server.Connected,
		})
		log.Printf("[app] 一个软件模式：%d 个伴随进程受管；退出本进程即全部关闭", len(companions))
	}

	sk := &sink.Sink{
		GroupID:           cfg.Sink.GroupID,
		DryRun:            cfg.Sink.DryRun,
		GuardTemplateSink: config.IsTemplateGroupID(cfg.Sink.GroupID),
		MaxPerHour:        cfg.Sink.MaxPerHour,
		DailyCap:          cfg.Sink.DailyCap,
		Sender:            server,
		Log:               log.Printf,
	}

	pl := pipeline.New(cfg, st, engine, classifier, sk)
	if verifier != nil {
		pl.SetVerifier(verifier)
	}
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
		var appStatus func() any
		if sup != nil {
			appStatus = func() any { return sup.Status() }
		}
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
			AppStatus: appStatus,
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
					if opt.managed {
						// 宿主模式：不弹浏览器、不把令牌拼进 URL；
						// 只打印单行握手 JSON，令牌由宿主自行读文件。
						if herr := emitHandshake(panel.URL(), webui.TokenPath(st.Dir()), cfgPath); herr != nil {
							log.Printf("握手行输出失败（宿主将拿不到面板信息）：%v", herr)
						}
					} else {
						u := panel.URL() + "#token=" + url.QueryEscape(tok)
						fmt.Println("管理面板：" + u)
						if opt.onPanel != nil {
							// 桌面窗口模式：把带令牌的地址交给窗口，不额外开浏览器。
							opt.onPanel(u)
						} else if !opt.gui && (!opt.appMode || cfg.OpenBrowserEnabled()) {
							go func() {
								time.Sleep(400 * time.Millisecond)
								openBrowser(u)
							}()
						}
					}
				}
			}
		}
	}

	if opt.gui && ws == nil {
		return errors.New("桌面窗口需要管理面板，但面板没有启动成功（端口被占用？）")
	}

	if cfg.Sink.DryRun {
		log.Printf("演练模式：判定结果只记录不外发；确认后把 sink.dry_run 改为 false 才真正转发")
	}

	ctx, stop := signal.NotifyContext(base, os.Interrupt, syscall.SIGTERM)
	defer stop()

	// 宿主壳被强杀/崩溃时引擎会变孤儿：父进程消失就随它一起走完整收尾。
	// （CleanupStale 只在下一次启动兜底，保不住本次的「零残留」。）
	if opt.managed {
		if ppid := parentPidFromEnv(); ppid > 0 {
			watchParent(ctx, ppid, ParentWatchInterval, log.Printf)
		}
	}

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

	// 核心监听先就位，再按配置顺序拉起伴随进程（协议端反向 WS 连回来即可用）。
	if sup != nil {
		sup.StartAll()
		go sup.Run(ctx)
	}

	<-ctx.Done()
	log.Printf("收到退出信号，正在收尾")
	if sup != nil {
		sup.BeginShutdown()
		sup.StopByHealth(supervisor.HealthOneBot) // 先停消息来源（协议端）
	}
	if ws != nil {
		sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = ws.Shutdown(sctx)
		cancel()
	}
	// 把缓冲里剩余的判定跑完（训练数据不会因此外发）——此时模型代理仍在运行。
	fctx, fcancel := context.WithTimeout(context.Background(), 5*time.Second)
	if err := pl.Flush(fctx); err != nil {
		log.Printf("收尾判定失败：%v", err)
	}
	fcancel()
	if sup != nil {
		sup.StopAll() // 余下伴随进程（如模型代理）最后关闭
	}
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

// appCompanions 把配置里的伴随进程转成监督器条目；dir / log 支持 ~。
func appCompanions(cfg *config.Config, cfgPath string) ([]supervisor.Companion, error) {
	baseDir, _ := filepath.Abs(filepath.Dir(cfgPath))
	out := make([]supervisor.Companion, 0, len(cfg.App.Companions))
	seen := make(map[string]bool, len(cfg.App.Companions))
	for _, c := range cfg.App.Companions {
		if !c.EnabledValue() {
			continue
		}
		if c.Name == "" {
			return nil, errors.New("app.companions 存在缺少 name 的条目")
		}
		if seen[c.Name] {
			return nil, fmt.Errorf("app.companions 名称重复：%s", c.Name)
		}
		seen[c.Name] = true
		if len(c.Command) == 0 {
			return nil, fmt.Errorf("app.companions.%s.command 为空", c.Name)
		}
		health := supervisor.Health(c.Health)
		switch health {
		case "", supervisor.HealthProcess, supervisor.HealthTCP, supervisor.HealthOneBot:
		default:
			return nil, fmt.Errorf("app.companions.%s.health 无效：%q（可选 process/tcp/onebot）", c.Name, c.Health)
		}
		logPath := c.Log
		if logPath == "" {
			logPath = filepath.Join(cfg.Storage.Path, "app-logs", c.Name+".log")
		} else {
			logPath = expandHome(logPath, baseDir)
		}
		out = append(out, supervisor.Companion{
			Name:    c.Name,
			Command: c.Command,
			Dir:     expandHome(c.Dir, baseDir),
			LogPath: logPath,
			Port:    c.Port,
			Health:  health,
		})
	}
	return out, nil
}

// expandHome 展开 ~，并把相对路径解析到配置目录下（伴随进程的工作目录
// 不该随启动时的 shell 位置漂移）。
func expandHome(p, baseDir string) string {
	if p == "" {
		return ""
	}
	if p == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
		return p
	}
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[2:])
		}
		return p
	}
	if filepath.IsAbs(p) || baseDir == "" {
		return p
	}
	return filepath.Join(baseDir, p)
}
// ---------- 配置路径解析（单一事实来源） ----------

// ResolveConfigPath 为「宿主拉起引擎」与「双击启动」解析配置绝对路径。
// 查找顺序：显式路径 → QUNSHAO_DIR → 可执行文件旁的 deploy_dir.txt →
// bundle Resources 的 deploy_dir.txt → 可执行文件目录 → ~/qunshao。
// 找到后把工作目录切到配置所在目录（storage.path 等相对路径与命令行一致）；
// 全都找不到则当全新用户，在 ~/qunshao 生成一份模板。
//
// 壳（Swift）只消费本函数的输出，不自行实现目录查找链——否则
// deploy_dir.txt / QUNSHAO_DIR 的语义会出现第二份真相。
func ResolveConfigPath(given string) (string, error) {
	return resolveConfigPathFromExeDir(given, "")
}

// resolveConfigPathFromExeDir 与 ResolveConfigPath 相同，但允许注入 exeDir，
// 使「deploy_dir.txt 摆在哪」成为可测的逻辑而非环境事实。
// exeDir 为空表示按真实可执行文件路径推导（即保留旧行为）。
func resolveConfigPathFromExeDir(given, exeDir string) (string, error) {
	if fi, err := os.Stat(given); err == nil && !fi.IsDir() {
		return chdirToConfig(given)
	}
	var dirs []string
	if d := strings.TrimSpace(os.Getenv("QUNSHAO_DIR")); d != "" {
		dirs = append(dirs, d)
	}
	if exeDir == "" {
		if exe, err := os.Executable(); err == nil {
			if r, err := filepath.EvalSymlinks(exe); err == nil {
				exe = r
			}
			exeDir = filepath.Dir(exe)
		}
	}
	if exeDir != "" {
		dirs = append(dirs,
			readDirFile(filepath.Join(exeDir, "deploy_dir.txt")),
			readDirFile(filepath.Join(exeDir, "..", "Resources", "deploy_dir.txt")),
			exeDir,
		)
	}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, "qunshao"))
	}
	for _, d := range dirs {
		if d == "" {
			continue
		}
		d = expandHomeDir(d)
		if fi, err := os.Stat(d); err != nil || !fi.IsDir() {
			continue
		}
		p := filepath.Join(d, "config.yaml")
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return chdirToConfig(p)
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	base := filepath.Join(home, "qunshao")
	if err := os.MkdirAll(base, 0o755); err != nil {
		return "", err
	}
	p := filepath.Join(base, "config.yaml")
	if _, err := os.Stat(p); errors.Is(err, os.ErrNotExist) {
		if err := os.WriteFile(p, []byte(InitTemplate), 0o644); err != nil {
			return "", err
		}
		log.Printf("[app] 首次启动：已在 %s 生成配置模板", p)
	}
	return chdirToConfig(p)
}

func chdirToConfig(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	if err := os.Chdir(filepath.Dir(abs)); err != nil {
		return "", err
	}
	return abs, nil
}

// readDirFile 读一行小文件（deploy_dir.txt）；不存在或不可读返回空串。
func readDirFile(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func expandHomeDir(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	return p
}
