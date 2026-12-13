// 群哨 GroupSentinel —— QQ 群消息 LLM 监控过滤与转发。
//
// 用法：
//
//	qunshao init -c config.yaml   # 生成配置模板
//	qunshao webui -c config.yaml  # 启动服务并打开管理面板（首次配置向导）
//	qunshao run -c config.yaml    # 启动常驻服务
//	qunshao app -c config.yaml    # 「一个软件」模式：连同协议端/模型代理一起受管
//	qunshao app --gui             # 同上，但面板开在原生桌面窗口里（macOS GUI 构建）
//	qunshao app --managed        # 由原生宿主壳（macOS Swift 版）拉起：
//	                             # 不弹浏览器，打印一行 JSON 握手；父进程退出即收尾
//	qunshao status -c config.yaml # 最近24小时统计
//	qunshao digest -c config.yaml # 打印一份日报
package main

import (
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/watsonagenda/groupsentinel/internal/app"
	"github.com/watsonagenda/groupsentinel/internal/config"
	"github.com/watsonagenda/groupsentinel/internal/desktop"
	"github.com/watsonagenda/groupsentinel/internal/llm"
	"github.com/watsonagenda/groupsentinel/internal/pipeline"
	"github.com/watsonagenda/groupsentinel/internal/rules"
	"github.com/watsonagenda/groupsentinel/internal/sink"
	"github.com/watsonagenda/groupsentinel/internal/store"
)


func main() {
	if len(os.Args) < 2 {
		// 双击 .app 启动（无参数）时直接进桌面窗口；命令行构建保持原来的用法提示。
		if desktop.Available() {
			os.Args = append(os.Args, "app", "--gui")
		} else {
			usage()
			os.Exit(2)
		}
	}
	cmd := os.Args[1]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	cfgPath := fs.String("c", "config.yaml", "配置文件路径")
	cleanup := fs.Bool("cleanup", false, "app 模式：只清理上次运行遗留的伴随进程后退出")
	gui := fs.Bool("gui", false, "app 模式：面板开在原生桌面窗口里（仅 macOS GUI 构建）")
	managed := fs.Bool("managed", false, "app 模式：由原生宿主壳拉起（不弹浏览器，打印一行 JSON 握手；父进程退出即随之收尾）")
	_ = fs.Parse(os.Args[2:]) // 不解析的话 -c 永远不生效（v0.2 修复）
	switch cmd {
	case "init":
		body := strings.ReplaceAll(app.InitTemplate(), "REPLACE_WITH_ACCESS_TOKEN", randomToken())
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
		if *managed {
			cfgFile, err := app.ResolveConfigPath(*cfgPath)
			if err != nil {
				fatal(err)
			}
			if err := app.RunManaged(cfgFile); err != nil {
				fatal(err)
			}
			return
		}
		if *gui {
			cfgFile, err := app.ResolveConfigPath(*cfgPath)
			if err != nil {
				fatal(err)
			}
			if err := setupGUILog(cfgFile); err != nil {
				fatal(err)
			}
			if err := app.RunAppGUI(cfgFile); err != nil {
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
  app     -c config.yaml --gui       面板开在原生桌面窗口（macOS 桌面版）
  app     -c config.yaml --managed   由原生宿主壳拉起：不弹浏览器，打印 JSON 握手行；
                                     QUNSHAO_PARENT_PID 指定的父进程退出即随之收尾
  app     -c config.yaml --cleanup   只清理上次运行遗留的伴随进程
  status  -c config.yaml   最近24小时统计
  digest  -c config.yaml   打印一份日报`)
}

// setupGUILog 让日志同时写进控制台和部署目录的 app-console.log：
// Finder 双击启动没有终端，文件日志是排查问题的唯一通道。
func setupGUILog(cfgPath string) error {
	logPath := filepath.Join(filepath.Dir(cfgPath), "app-console.log")
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("无法写入日志 %s：%w", logPath, err)
	}
	log.SetOutput(io.MultiWriter(os.Stderr, f))
	log.Printf("[app] 群哨 %s 桌面版启动；配置：%s", app.Version(), cfgPath)
	return nil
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
