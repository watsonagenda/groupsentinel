// 群哨 GroupSentinel —— QQ 群消息 LLM 监控过滤与转发。
//
// 用法：
//
//	qunshao init -c config.yaml   # 生成配置模板
//	qunshao webui -c config.yaml  # 启动服务并打开管理面板（首次配置向导）
//	qunshao run -c config.yaml    # 启动常驻服务
//	qunshao app -c config.yaml    # 「一个软件」模式：连同协议端/模型代理一起受管
//	qunshao status -c config.yaml # 最近24小时统计
//	qunshao digest -c config.yaml # 打印一份日报
package main

import (
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/watsonagenda/groupsentinel/internal/app"
	"github.com/watsonagenda/groupsentinel/internal/config"
	"github.com/watsonagenda/groupsentinel/internal/llm"
	"github.com/watsonagenda/groupsentinel/internal/pipeline"
	"github.com/watsonagenda/groupsentinel/internal/rules"
	"github.com/watsonagenda/groupsentinel/internal/sink"
	"github.com/watsonagenda/groupsentinel/internal/store"
)

const template = `# 群哨配置模板（init 生成）

account:
  master_qq: ""        # 你的主号 QQ：在目标群里发命令时据此识别你（可选；群哨没有私聊通道）
  bot_qq: ""           # 协议端登录的小号，仅作记录

source:
  host: 127.0.0.1      # OneBot 反向 WS 监听地址；改 0.0.0.0 时务必保留下面的 token
  port: 8091           # 协议端连这里，例如 ws://<机器IP>:8091
  access_token: "REPLACE_WITH_ACCESS_TOKEN"  # init 已自动生成；协议端里填同一个

rules:
  group_allowlist:           # 【必填】只监控这些群号，替换成真实群号
    - "REPLACE_WITH_GROUP_ID"
  drop_patterns: []          # 命中即记录但不再送模型
    # - "广告|拉票|砍价|拼团"
    # - "^\\[图片\\]$"
  keep_patterns: []          # 命中直接送模型
    # - "@全体|@all|截止|维护通知"
  sender_blacklist: []
  sender_whitelist: []

llm:
  provider: off               # off=先只记录不过模型；换成 openai_compatible 并填下面三项
  base_url: ""                # 例如 https://api.deepseek.com/v1
  api_key: ""                 # 建议环境变量注入（QUNSHAO_LLM_API_KEY），不要把真 key 提交到仓库
  model: ""
  interest_profile: |
    我关注：@我的消息、截止时间/突发变更、有用的资源，以及「简单能直接参与」的活动——
    直接领取（点开就领）、关键词搜索（淘宝/美团/大众点评搜关键词参与）、简单预约（预约即得）。
    不感兴趣：需要消费、拉人助力、做复杂任务的活动；日常灌水、复读、广告、拉票砍价、无关闲聊。
    日常签到类活动最多进日报。
  max_examples: 8              # 带几条你的纠正进 prompt
  timeout_seconds: 30
  analysis_timeout_seconds: 120   # 分析（画像/规则提炼）单次超时
  analyze_max_cards: 200          # 分析最多读入多少张已确认卡片
  batch:
    max_size: 15               # 攒够 N 条判一次
    max_wait_seconds: 20       # 或最多等 N 秒

activity:
  enabled: true                # 活动偏好：直接领取/关键词搜索/简单预约优先；要花钱/很复杂的跳过
  promote_simple: true         # 简单活动即使模型只给「日报」也升级为立即转发

cluster:
  enabled: true                # 让判定看到同一发送者的较早消息（同一活动拆几条发也能读懂）
  window_seconds: 600          # 上文字脉窗口（秒）

verify:
  enabled: false               # 可选：转发前联网核实。开启后消息关键词会发送到搜索服务
  search:
    provider: ""               # bocha（国内）/ zhipu（国内）/ tavily（海外），都自带免费额度
    api_key: ""                # 建议用环境变量 QUNSHAO_VERIFY_SEARCH_KEY，避免写进配置文件
    # endpoint: ""             # 可选：覆盖服务商默认地址
  # llm:                       # 可选：核实用第二个（便宜/免费）模型；不写就用主模型
  #   base_url: "https://..."
  #   api_key: ""              # 或环境变量 QUNSHAO_VERIFY_LLM_API_KEY
  #   model: ""
  max_per_hour: 10             # 每小时最多核实几条（防止刷爆额度）
  daily_cap: 50
  timeout_seconds: 12
  max_results: 5

sink:
  group_id: "REPLACE_WITH_SINK_GROUP"  # 【必填】唯一目标群，替换成真实群号
  dry_run: true         # true 只记日志不发送；改 false 才真正外发
  max_per_hour: 20      # 每小时转发上限
  daily_cap: 200        # 每日转发总量上限

digest:
  time: "21:00"
  hours: 24

storage:
  path: data

webui:
  enabled: true         # 本地管理面板（配置 / 采样训练 / 待定队列 / 规则）
  host: 127.0.0.1       # 只监听本机；不要暴露到公网
  port: 8092
  allow_remote: false   # 非回环监听必须显式打开，并自行承担未加密传输风险
  session_days: 7

train:
  target_count: 400     # 采样条数（到量即停）
  target_hours: 168     # 或采样时长（小时），与条数先到为准
  max_count: 1000       # 条数硬上限
  min_confirmed: 30     # 允许分析的最少人工确认数

app:
  # 可选：把整条链路装进一个软件（qunshao app）。
  # 打开 = 按顺序拉起下面的伴随进程并在断链时自动补起；退出 = 全部停止，零残留。
  # open_browser: true
  # companions:
  #   - name: proxy            # 模型故障转移代理（可选）
  #     command: ["node", "proxy.mjs"]
  #     dir: "~/groupsentinel-test/llm-proxy"
  #     port: 8788             # 本机 TCP 健康检查
  #   - name: qq               # QQ + NapCat 协议端
  #     command: ["/Applications/QQ.app/Contents/MacOS/QQ", "--no-sandbox", "-q", "123456"]
  #     dir: "~/groupsentinel-test/napcat-mac"
  #     health: onebot         # 以「协议端已连上群哨」为健康标准
  # restart:                   # 自动补链的约束，防止崩溃循环
  #   max_restarts: 5          # 30 分钟窗口内最多自动重启次数
  #   window_minutes: 30
  #   min_backoff_seconds: 2
  #   max_backoff_seconds: 120
`

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	cmd := os.Args[1]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	cfgPath := fs.String("c", "config.yaml", "配置文件路径")
	cleanup := fs.Bool("cleanup", false, "app 模式：只清理上次运行遗留的伴随进程后退出")
	_ = fs.Parse(os.Args[2:]) // 不解析的话 -c 永远不生效（v0.2 修复）
	switch cmd {
	case "init":
		body := strings.ReplaceAll(template, "REPLACE_WITH_ACCESS_TOKEN", randomToken())
		if err := os.WriteFile(*cfgPath, []byte(body), 0o644); err != nil {
			fatal(err)
		}
		fmt.Printf("已生成 %s，填好 account.master_qq / rules.group_allowlist / sink.group_id 即可\n",
			mustAbs(*cfgPath))
	case "run":
		if err := app.Run(*cfgPath); err != nil {
			fatal(err)
		}
	case "webui":
		if err := app.RunWebUI(*cfgPath); err != nil {
			fatal(err)
		}
	case "app":
		if *cleanup {
			if err := app.RunAppCleanup(*cfgPath); err != nil {
				fatal(err)
			}
			return
		}
		if err := app.RunApp(*cfgPath); err != nil {
			fatal(err)
		}
	case "status", "digest":
		if err := readOnlyCommand(*cfgPath, cmd); err != nil {
			fatal(err)
		}
	case "-h", "--help", "help":
		usage()
	default:
		fmt.Printf("未知命令：%s\n", cmd)
		usage()
		os.Exit(2)
	}
}

// readOnlyCommand 为 status/digest 装配一条最小流水线（不外发）。
func readOnlyCommand(cfgPath, cmd string) error {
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
	pl := pipeline.New(cfg, st, engine, llm.Off{}, &sink.Sink{})
	switch cmd {
	case "status":
		fmt.Println(pl.HandleCommand("状态"))
	case "digest":
		fmt.Println(pl.DigestText(cfg.Digest.Hours))
	}
	return nil
}

// randomToken 生成 init 模板用的随机协议端 token。
func randomToken() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%x", os.Getpid())
	}
	return hex.EncodeToString(buf)
}

func usage() {
	fmt.Println(`群哨 GroupSentinel

命令：
  init    -c config.yaml   生成配置模板
  webui   -c config.yaml   启动服务并打开管理面板（浏览器里完成配置/采样训练）
  run     -c config.yaml   启动常驻服务
  app     -c config.yaml   「一个软件」模式：连同协议端/模型代理一起受管
                           （打开=全链运行并自动补链；退出=全部停止零残留）
  app     -c config.yaml --cleanup   只清理上次运行遗留的伴随进程
  status  -c config.yaml   最近24小时统计
  digest  -c config.yaml   打印一份日报`)
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "错误："+err.Error())
	os.Exit(1)
}

func mustAbs(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	return abs
}
