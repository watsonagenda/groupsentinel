// 群哨 GroupSentinel —— QQ 群消息 LLM 监控过滤与转发。
//
// 用法：
//
//	qunshao init -c config.yaml   # 生成配置模板
//	qunshao run -c config.yaml    # 启动常驻服务
//	qunshao status -c config.yaml # 最近24小时统计
//	qunshao digest -c config.yaml # 打印一份日报
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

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
  master_qq: ""        # 你的主号 QQ：命令与日报的接收方
  bot_qq: ""           # 协议端登录的小号，仅作记录

source:
  host: 0.0.0.0        # OneBot 反向 WS 监听地址
  port: 8091           # 协议端连这里，例如 ws://<机器IP>:8091
  access_token: ""     # 两边保持一致

rules:
  group_allowlist: []        # 【必填】只监控这些群号
  drop_patterns: []          # 命中即记录但不再送模型
    # - "淘口令|\\$\\(.*\\)\\$"
    # - "限地区|仅限.{0,8}地区|地区专享"
  keep_patterns: []          # 命中直接送模型
    # - "免单|漏洞|BUG|神价"
  sender_blacklist: []
  sender_whitelist: []

llm:
  provider: openai_compatible  # off 表示不过模型，全部进日报
  base_url: https://api.deepseek.com/v1
  api_key: ""                  # 建议用环境变量注入后自行替换
  model: deepseek-chat
  interest_profile: |
    我对以下感兴趣：真正的漏洞价/免单/BUG车、限时大额通用红包、话费/外卖大额券、群友分享的小道消息。
    我不感兴趣：每日固定推品、淘口令转链、拉人打卡、仅限部分地区/新用户的活动。
  max_examples: 8              # 带几条你的纠正进 prompt
  timeout_seconds: 30
  batch:
    max_size: 15               # 攒够 N 条判一次
    max_wait_seconds: 20       # 或最多等 N 秒

sink:
  group_id: ""          # 【必填】唯一目标群，转发只进这里
  dry_run: true         # true 只记日志不发送；改 false 才真正外发
  max_per_hour: 20      # 每小时转发上限
  daily_cap: 200        # 每日转发总量上限

digest:
  time: "21:00"
  hours: 24

storage:
  path: data
`

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	cmd := os.Args[1]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	cfgPath := fs.String("c", "config.yaml", "配置文件路径")
	switch cmd {
	case "init":
		if err := os.WriteFile(*cfgPath, []byte(template), 0o644); err != nil {
			fatal(err)
		}
		fmt.Printf("已生成 %s，填好 account.master_qq / rules.group_allowlist / sink.group_id 即可\n",
			mustAbs(*cfgPath))
	case "run":
		if err := app.Run(*cfgPath); err != nil {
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

func usage() {
	fmt.Println(`群哨 GroupSentinel

命令：
  init    -c config.yaml   生成配置模板
  run     -c config.yaml   启动常驻服务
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
