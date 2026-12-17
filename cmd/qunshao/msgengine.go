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

const qqCompanionName = "qq"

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

func isQQNumber(value string) bool {
	if value == "" {
		return false
	}
	for _, ch := range value {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	return true
}

func managedQQCompanion(qqAppDir, botQQ string) config.AppCompanion {
	command := []string{
		filepath.Join(qqAppDir, "Contents", "MacOS", "QQ"),
		"--no-sandbox",
	}
	if qq := strings.TrimSpace(botQQ); isQQNumber(qq) {
		command = append(command, "-q", qq)
	}
	return config.AppCompanion{
		Name:    qqCompanionName,
		Command: command,
		Health:  "onebot",
	}
}

func sameStringSlice(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func sameCompanion(left, right config.AppCompanion) bool {
	return left.Name == right.Name &&
		left.EnabledValue() == right.EnabledValue() &&
		sameStringSlice(left.Command, right.Command) &&
		left.Dir == right.Dir &&
		left.Log == right.Log &&
		left.Port == right.Port &&
		left.Health == right.Health
}

func isManagedQQCompanion(companion config.AppCompanion, qqAppDir string) bool {
	if companion.Name != qqCompanionName ||
		!companion.EnabledValue() ||
		companion.Dir != "" ||
		companion.Log != "" ||
		companion.Port != 0 ||
		companion.Health != "onebot" {
		return false
	}
	command := companion.Command
	if len(command) != 2 && len(command) != 4 {
		return false
	}
	executable := filepath.Join(qqAppDir, "Contents", "MacOS", "QQ")
	if filepath.Clean(command[0]) != filepath.Clean(executable) || command[1] != "--no-sandbox" {
		return false
	}
	return len(command) == 2 || (command[2] == "-q" && isQQNumber(command[3]))
}

func mergeManagedQQCompanion(
	companions []config.AppCompanion,
	qqAppDir string,
	botQQ string,
) ([]config.AppCompanion, bool, error) {
	desired := managedQQCompanion(qqAppDir, botQQ)
	merged := make([]config.AppCompanion, 0, len(companions)+1)
	found := false
	changed := false
	for _, companion := range companions {
		if companion.Name != qqCompanionName {
			merged = append(merged, companion)
			continue
		}
		if !isManagedQQCompanion(companion, qqAppDir) {
			return nil, false, errors.New("app.companions 已有一个名为 qq 的非受管伴随进程；请先改名或移除后再安装群哨消息引擎")
		}
		if found {
			changed = true
			continue
		}
		found = true
		if sameCompanion(companion, desired) {
			merged = append(merged, companion)
		} else {
			merged = append(merged, desired)
			changed = true
		}
	}
	if !found {
		merged = append(merged, desired)
		changed = true
	}
	return merged, changed, nil
}

func removeManagedQQCompanion(
	companions []config.AppCompanion,
	qqAppDir string,
) ([]config.AppCompanion, bool) {
	kept := make([]config.AppCompanion, 0, len(companions))
	changed := false
	for _, companion := range companions {
		if companion.Name == qqCompanionName && isManagedQQCompanion(companion, qqAppDir) {
			changed = true
			continue
		}
		kept = append(kept, companion)
	}
	return kept, changed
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
		switch {
		case errors.Is(err, msgengine.ErrStateNotFound):
			if err := r.removeManagedQQCompanion(); err != nil {
				return err
			}
			return r.printState(msgengine.State{Schema: 1, Installed: false, Restorable: false})
		case errors.Is(err, msgengine.ErrQQUpgraded):
			if err := r.removeManagedQQCompanion(); err != nil {
				return err
			}
			fmt.Fprintln(stdout, "QQ 已升级：保留了 QQ 新入口，群哨消息引擎文件已删除")
			return nil
		case err != nil:
			return err
		}
		if st.Installed {
			return r.printState(st)
		}
		if err := r.removeManagedQQCompanion(); err != nil {
			return err
		}
		fmt.Fprintln(stdout, "QQ 入口已还原，消息引擎文件已删除")
		return nil
	case "install":
		cfg, source, err := r.installInputs()
		if err != nil {
			return err
		}
		token := strings.TrimSpace(cfg.Source.AccessToken)
		onebot, err := msgengine.OneBotConfigFor(
			msgengine.Config{Host: cfg.Source.Host, Port: cfg.Source.Port, Token: token},
			cfg.Source.Host,
			cfg.Source.Port,
		)
		if err != nil {
			return err
		}
		companions, changed, err := mergeManagedQQCompanion(
			cfg.App.Companions,
			r.paths.QQAppDir,
			cfg.Account.BotQQ,
		)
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
		if changed {
			if err := r.saveCompanions(companions); err != nil {
				return err
			}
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

func (r *msgEngineRunner) saveCompanions(companions []config.AppCompanion) error {
	overrides, err := config.LoadOverrides(r.cfgPath)
	if err != nil {
		return fmt.Errorf("读取配置覆盖层失败：%w", err)
	}
	if overrides == nil {
		overrides = &config.Overrides{}
	}
	if overrides.App == nil {
		overrides.App = &config.AppOverride{}
	}
	saved := make([]config.AppCompanion, len(companions))
	copy(saved, companions)
	overrides.App.Companions = &saved
	if _, err := config.SaveOverrides(r.cfgPath, overrides); err != nil {
		return fmt.Errorf("保存受管 QQ 伴随进程配置失败：%w", err)
	}
	return nil
}

func (r *msgEngineRunner) removeManagedQQCompanion() error {
	cfg, err := config.Load(r.cfgPath)
	if err != nil {
		return err
	}
	companions, changed := removeManagedQQCompanion(cfg.App.Companions, r.paths.QQAppDir)
	if !changed {
		return nil
	}
	return r.saveCompanions(companions)
}

func (r *msgEngineRunner) installInputs() (*config.Config, msgengine.InstallSource, error) {
	cfg, err := config.Load(r.cfgPath)
	if err != nil {
		return nil, msgengine.InstallSource{}, err
	}
	token := strings.TrimSpace(cfg.Source.AccessToken)
	if !config.AccessTokenConfigured(token) {
		return nil, msgengine.InstallSource{}, errors.New("群哨消息引擎缺少有效访问令牌；先完成消息收发端令牌配置")
	}
	source, err := findMsgEngineSource()
	if err != nil {
		return nil, msgengine.InstallSource{}, err
	}
	return cfg, source, nil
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
