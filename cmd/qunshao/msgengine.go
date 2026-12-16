package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/watsonagenda/groupsentinel/internal/config"
	"github.com/watsonagenda/groupsentinel/internal/msgengine"
)

type msgEngineRunner struct {
	cfgPath   string
	paths     msgengine.Paths
	restorer  func(msgengine.Paths) (msgengine.State, error)
	statuser  func(msgengine.Paths) (msgengine.State, error)
	installer func(msgengine.Options) (msgengine.State, error)
	output    io.Writer
}

func installSourcePath(exeDir string) []string {
	return []string{
		filepath.Join(exeDir, "..", "Resources", msgengine.EngineDirName),
		filepath.Join(exeDir, msgengine.EngineDirName),
	}
}

func newMsgEngineRunner(cfgPath string) (*msgEngineRunner, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return &msgEngineRunner{
		cfgPath: cfgPath,
		paths: msgengine.Paths{
			QQAppDir:     "/Applications/QQ.app",
			ContainerDir: filepath.Join(home, "Library", "Containers", "com.tencent.qq", "Data"),
			HomeDir:      home,
		},
		restorer:  func(p msgengine.Paths) (msgengine.State, error) { return msgengine.Restore(p) },
		statuser:  func(p msgengine.Paths) (msgengine.State, error) { return msgengine.Status(p) },
		installer: func(o msgengine.Options) (msgengine.State, error) { return msgengine.Install(o) },
		output:    os.Stdout,
	}, nil
}

func (r *msgEngineRunner) run(action string, stdout io.Writer) error {
	switch action {
	case "status":
		st, err := r.statuser(r.paths)
		if err != nil {
			if errors.Is(err, msgengine.ErrStateNotFound) {
				return r.printState(msgengine.State{Schema: 1, Installed: false, Restorable: false})
			}
			return err
		}
		return r.printState(st)
	case "restore":
		st, err := r.restorer(r.paths)
		if err != nil {
			if errors.Is(err, msgengine.ErrStateNotFound) {
				return r.printState(msgengine.State{Schema: 1, Installed: false, Restorable: false})
			}
			return err
		}
		if st.Installed {
			return r.printState(st)
		}
		fmt.Fprintln(stdout, "QQ 入口已还原，消息引擎文件已删除")
		return nil
	case "install":
		source, token, host, port, err := r.installInputs()
		if err != nil {
			return err
		}
		onebot, err := msgengine.OneBotConfigFor(msgengine.Config{Host: host, Port: port, Token: token}, host, port)
		if err != nil {
			return err
		}
		st, err := r.installer(msgengine.Options{Paths: r.paths, Source: source})
		if err != nil {
			return err
		}
		configPath := msgengine.OneBotConfigPath(r.paths)
		if err := msgengine.WriteOneBotConfig(configPath, onebot); err != nil {
			return err
		}
		if _, err := msgengine.ReadOneBotConfig(configPath); err != nil {
			return err
		}
		return r.printState(st)
	default:
		return fmt.Errorf("未知消息引擎操作：%s", action)
	}
}

func (r *msgEngineRunner) printState(st msgengine.State) error {
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	_, err = r.output.Write(raw)
	return err
}

func (r *msgEngineRunner) installInputs() (msgengine.InstallSource, string, string, int, error) {
	cfg, err := config.Load(r.cfgPath)
	if err != nil {
		return msgengine.InstallSource{}, "", "", 0, err
	}
	token := strings.TrimSpace(cfg.Source.AccessToken)
	if !config.AccessTokenConfigured(token) {
		return msgengine.InstallSource{}, "", "", 0, errors.New("群哨消息引擎缺少有效访问令牌；先完成消息收发端令牌配置")
	}
	source, err := findMsgEngineSource()
	if err != nil {
		return msgengine.InstallSource{}, "", "", 0, err
	}
	return source, token, cfg.Source.Host, cfg.Source.Port, nil
}

func findMsgEngineSource() (msgengine.InstallSource, error) {
	var candidates []string
	if exe, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		exeDir := filepath.Dir(exe)
		candidates = append(candidates, installSourcePath(exeDir)...)
	}
	var lastErr error
	for _, candidate := range candidates {
		source, err := msgengine.ValidateBundleSource(candidate)
		if err == nil {
			return source, nil
		}
		lastErr = err
	}
	if lastErr != nil {
		return msgengine.InstallSource{}, lastErr
	}
	return msgengine.InstallSource{}, errors.New("群哨消息引擎资源未找到")
}
