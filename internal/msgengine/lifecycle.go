package msgengine

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

type packageEntry struct {
	Main string `json:"main"`
}

func status(p Paths) (State, error) {
	paths, err := normalizePaths(p)
	if err != nil {
		return State{}, err
	}
	raw, err := os.ReadFile(statePath(paths))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return State{Schema: stateSchema}, ErrStateNotFound
		}
		return State{}, fmt.Errorf("读取消息引擎状态失败：%w", err)
	}
	var st State
	if err := json.Unmarshal(raw, &st); err != nil {
		return State{}, fmt.Errorf("解析消息引擎状态失败：%w", err)
	}
	if st.Schema != stateSchema {
		return State{}, errors.New("消息引擎状态版本不受支持")
	}
	st.Installed = true
	st.Restorable = st.OriginalMain != "" && st.OriginalPackageSHA != ""
	if st.Restorable {
		if _, exists, err := regularFile(st.PackageBackupPath); err != nil || !exists {
			st.Restorable = false
		}
	}
	return st, nil
}

func install(opts Options) (State, error) {
	if opts.Source.dir == "" || opts.Source.manifest.Version == "" || opts.Source.manifest.Digest == "" {
		return State{}, ErrNoSource
	}
	paths, err := normalizePaths(opts.Paths)
	if err != nil {
		return State{}, err
	}
	if _, exists, err := regularDir(paths.QQAppDir); err != nil || !exists {
		return State{}, ErrMissingQQApp
	}
	pkg := packagePath(paths)
	pkgPerm, exists, err := regularFile(pkg)
	if err != nil || !exists {
		return State{}, ErrMissingQQPackage
	}

	before, err := status(paths)
	if err != nil && !errors.Is(err, ErrStateNotFound) {
		return State{}, err
	}
	if before.Installed &&
		before.SourceDigest == opts.Source.digest &&
		before.Version == opts.Source.version &&
		loaderArtifactsExist(paths) {
		current, err := os.ReadFile(pkg)
		if err != nil {
			return State{}, ErrMissingQQPackage
		}
		var currentEntry packageEntry
		if err := json.Unmarshal(current, &currentEntry); err != nil ||
			strings.TrimSpace(currentEntry.Main) == "" ||
			currentEntry.Main != before.PatchedMain {
			return State{}, errors.New("QQ 入口已被外部修改，请先还原或重装 QQ")
		}
		return before, nil
	}

	raw, err := os.ReadFile(pkg)
	if err != nil {
		return State{}, ErrMissingQQPackage
	}
	var current packageEntry
	if err := json.Unmarshal(raw, &current); err != nil || strings.TrimSpace(current.Main) == "" {
		return State{}, errors.New("群哨消息引擎无法识别 QQ 入口配置")
	}
	nextMain, err := mainToLoader(paths.QQAppDir, documentDir(paths))
	if err != nil {
		return State{}, err
	}

	if !before.Installed {
		return freshInstall(opts, paths, raw, pkgPerm, current.Main, nextMain)
	}
	return upgradeInstall(opts, paths, before, pkg, pkgPerm, raw, current.Main, nextMain)
}

func freshInstall(
	opts Options,
	paths Paths,
	raw []byte,
	pkgPerm os.FileMode,
	originalMain string,
	nextMain string,
) (State, error) {
	backup := backupPath(paths)
	if _, exists, err := regularFile(backup); err != nil {
		return State{}, err
	} else if exists {
		backupRaw, err := os.ReadFile(backup)
		if err != nil {
			return State{}, fmt.Errorf("读取 QQ 入口备份失败：%w", err)
		}
		if !bytes.Equal(backupRaw, raw) {
			return State{}, errors.New("QQ 入口备份已存在但没有安装状态，请先确认 QQ 是否被其他工具修改")
		}
		return recoverFreshInstall(opts, paths, raw)
	}
	if err := writeFileAtomic(backup, raw, pkgPerm); err != nil {
		return State{}, fmt.Errorf("备份 QQ 入口失败：%w", err)
	}

	if err := installPayload(opts.Source.dir, paths); err != nil {
		return State{}, err
	}
	if err := writeFileAtomic(packagePath(paths), patchedPackage(raw, nextMain), pkgPerm); err != nil {
		return State{}, fmt.Errorf("修改 QQ 入口失败：%w", err)
	}

	st := State{
		Schema:             stateSchema,
		Version:            opts.Source.version,
		SourceDigest:       opts.Source.digest,
		InstalledAt:        opts.Now.UTC(),
		PackageBackupPath:  backup,
		PatchedMain:        nextMain,
		OriginalMain:       originalMain,
		OriginalPackageSHA: sha256Hex(raw),
		Restorable:         true,
	}
	if err := writeJSONAtomic(statePath(paths), st, 0o600); err != nil {
		return State{}, fmt.Errorf("写入消息引擎状态失败：%w", err)
	}
	return st, nil
}

// recoverFreshInstall returns the install state for a prior run that created a
// backup but exited before writing state.json. The backup is trusted only when
// it exactly matches the current QQ entry, which rules out packages changed by
// QQ updates or other tools.
func recoverFreshInstall(opts Options, paths Paths, raw []byte) (State, error) {
	st := State{
		Schema:             stateSchema,
		PackageBackupPath:  backupPath(paths),
		OriginalPackageSHA: sha256Hex(raw),
	}
	if err := writeJSONAtomic(statePath(paths), st, 0o600); err != nil {
		return State{}, fmt.Errorf("写入消息引擎状态失败：%w", err)
	}
	return install(opts)
}

func sha256Hex(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func upgradeInstall(
	opts Options,
	paths Paths,
	before State,
	pkg string,
	pkgPerm os.FileMode,
	raw []byte,
	currentMain string,
	nextMain string,
) (State, error) {
	currentDigest, err := fileSHA256(pkg)
	if err != nil {
		return State{}, fmt.Errorf("读取 QQ 入口失败：%w", err)
	}
	if currentDigest != before.OriginalPackageSHA {
		switch currentMain {
		case before.PatchedMain:
			// QQ 升级可能保留了旧入口；只替换载荷，不用旧备份覆盖新 QQ。
		case before.OriginalMain:
			raw = patchedPackage(raw, nextMain)
		default:
			return State{}, errors.New("QQ 入口已被外部修改，请先还原或重装 QQ")
		}
	} else if currentMain != before.OriginalMain {
		return State{}, errors.New("QQ 入口已被外部修改，请先还原或重装 QQ")
	}

	if err := installPayload(opts.Source.dir, paths); err != nil {
		return State{}, err
	}
	if currentMain != before.PatchedMain {
		if err := writeFileAtomic(pkg, raw, pkgPerm); err != nil {
			return State{}, fmt.Errorf("恢复消息引擎入口失败：%w", err)
		}
	}
	st := before
	if currentDigest != before.OriginalPackageSHA && currentMain == before.PatchedMain {
		if _, exists, err := regularFile(backupPath(paths)); err != nil {
			return State{}, err
		} else if !exists {
			st.OriginalPackageSHA = currentDigest
		}
	}
	st.Version = opts.Source.version
	st.SourceDigest = opts.Source.digest
	st.InstalledAt = opts.Now.UTC()
	st.PatchedMain = nextMain
	st.Restorable = true
	if err := writeJSONAtomic(statePath(paths), st, 0o600); err != nil {
		return State{}, fmt.Errorf("写入消息引擎状态失败：%w", err)
	}
	if err := os.Remove(backupPath(paths)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return State{}, fmt.Errorf("清理 QQ 入口备份失败：%w", err)
	}
	return st, nil
}

func installPayload(sourceDir string, paths Paths) error {
	stage := engineDir(paths) + ".staging"
	if err := os.RemoveAll(stage); err != nil {
		return fmt.Errorf("准备消息引擎暂存目录失败：%w", err)
	}
	if err := copyTree(sourceDir, stage); err != nil {
		_ = os.RemoveAll(stage)
		return fmt.Errorf("复制消息引擎失败：%w", err)
	}
	if err := os.RemoveAll(engineDir(paths)); err != nil {
		_ = os.RemoveAll(stage)
		return fmt.Errorf("替换旧消息引擎失败：%w", err)
	}
	if err := os.Rename(stage, engineDir(paths)); err != nil {
		_ = os.RemoveAll(stage)
		return fmt.Errorf("提交消息引擎失败：%w", err)
	}
	if err := writeFileAtomic(loaderPath(paths), []byte(loaderSource(paths)), 0o600); err != nil {
		return fmt.Errorf("写入消息引擎加载器失败：%w", err)
	}
	return nil
}

func loaderArtifactsExist(paths Paths) bool {
	_, engineExists, err := regularDir(engineDir(paths))
	if err != nil || !engineExists {
		return false
	}
	_, loaderExists, err := regularFile(loaderPath(paths))
	return err == nil && loaderExists
}

func restore(paths Paths) (State, error) {
	p, err := normalizePaths(paths)
	if err != nil {
		return State{}, err
	}
	before, err := status(p)
	if err != nil {
		return State{}, err
	}
	if !before.Restorable {
		return State{}, ErrNotRestorable
	}
	backupPerm, exists, err := regularFile(before.PackageBackupPath)
	if err != nil || !exists {
		return State{}, ErrMissingBackup
	}
	raw, err := os.ReadFile(before.PackageBackupPath)
	if err != nil {
		return State{}, fmt.Errorf("读取 QQ 入口备份失败：%w", err)
	}
	var backup packageEntry
	if err := json.Unmarshal(raw, &backup); err != nil || backup.Main != before.OriginalMain {
		return State{}, ErrNotRestorable
	}

	digest, err := fileSHA256(packagePath(p))
	if err != nil {
		return State{}, fmt.Errorf("读取 QQ 入口失败：%w", err)
	}
	if digest != before.OriginalPackageSHA {
		if err := removeInstalled(p); err != nil {
			return State{}, err
		}
		return State{Schema: stateSchema}, ErrQQUpgraded
	}
	if err := writeFileAtomic(packagePath(p), raw, backupPerm); err != nil {
		return State{}, fmt.Errorf("恢复 QQ 入口失败：%w", err)
	}
	if err := removeInstalled(p); err != nil {
		return State{}, err
	}
	if err := os.Remove(before.PackageBackupPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return State{}, fmt.Errorf("删除 QQ 入口备份失败：%w", err)
	}
	return State{Schema: stateSchema}, nil
}

func removeInstalled(p Paths) error {
	if err := os.Remove(loaderPath(p)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("删除消息引擎加载器失败：%w", err)
	}
	if err := os.RemoveAll(engineDir(p)); err != nil {
		return fmt.Errorf("删除消息引擎失败：%w", err)
	}
	return nil
}
