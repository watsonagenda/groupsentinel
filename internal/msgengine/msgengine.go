// Package msgengine 管理 macOS QQ 客户端中群哨消息引擎的安装生命周期。
package msgengine

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// State 是安装器落盘的生命周期状态，也是 CLI 输出的安全子集。
type State struct {
	Schema             int       `json:"schema"`
	Installed          bool      `json:"installed"`
	Version            string    `json:"version,omitempty"`
	SourceDigest       string    `json:"source_digest,omitempty"`
	InstalledAt        time.Time `json:"installed_at,omitempty"`
	PackageBackupPath  string    `json:"package_backup_path,omitempty"`
	PatchedMain        string    `json:"patched_main,omitempty"`
	PatchedPackageSHA  string    `json:"patched_package_sha256,omitempty"`
	OriginalMain       string    `json:"original_main,omitempty"`
	OriginalPackageSHA string    `json:"original_package_sha256,omitempty"`
	Restorable         bool      `json:"restorable"`
}

// Paths are the host locations the installer touches.
type Paths struct {
	QQAppDir     string
	ContainerDir string
	HomeDir      string
}

// Config is read-only host connection inputs used by OneBotConfig.
type Config struct {
	Host  string
	Port  int
	Token string
}

// InstallSource is a prepared immutable payload directory.
type InstallSource struct {
	dir      string
	version  string
	digest   string
	manifest Manifest
}

// Manifest describes a bundle prepared from the app resources.
type Manifest struct {
	Schema    int    `json:"schema"`
	Version   string `json:"version"`
	Digest    string `json:"digest"`
	EntryFile string `json:"entry_file"`
}

// OneBotConfig is the connection payload installed for the engine.
type OneBotConfig struct {
	Network             OneBotNetwork `json:"network"`
	MusicSignURL        string        `json:"musicSignUrl"`
	EnableLocalFile2URL bool          `json:"enableLocalFile2Url"`
	ParseMultMsg        bool          `json:"parseMultMsg"`
	ImageDownloadProxy  string        `json:"imageDownloadProxy"`
	Timeout             OneBotTimeout `json:"timeout"`
}

type OneBotNetwork struct {
	HTTPServers      []struct{}        `json:"httpServers"`
	HTTPSServers     []struct{}        `json:"httpSseServers"`
	HTTPClients      []struct{}        `json:"httpClients"`
	WebSocketServers []struct{}        `json:"websocketServers"`
	WebSocketClients []WebSocketClient `json:"websocketClients"`
	Plugins          []struct{}        `json:"plugins"`
}

type OneBotTimeout struct {
	BaseTimeout       int `json:"baseTimeout"`
	UploadSpeedKBps   int `json:"uploadSpeedKBps"`
	DownloadSpeedKBps int `json:"downloadSpeedKBps"`
	MaxTimeout        int `json:"maxTimeout"`
}

// WebSocketClient points the installed engine back to Qunshao.
type WebSocketClient struct {
	Name              string `json:"name"`
	Enable            bool   `json:"enable"`
	URL               string `json:"url"`
	MessagePostFormat string `json:"messagePostFormat"`
	ReportSelfMessage bool   `json:"reportSelfMessage"`
	ReconnectInterval int    `json:"reconnectInterval"`
	Token             string `json:"token"`
	Debug             bool   `json:"debug"`
	HeartInterval     int    `json:"heartInterval"`
	VerifyCertificate bool   `json:"verifyCertificate"`
}

const (
	loaderName      = "qunshao-loader.js"
	manifestName    = "manifest.json"
	stateName       = "state.json"
	stateSchema     = 1
	onebotName      = "onebot11.json"
	defaultHost     = "127.0.0.1"
	defaultPort     = 8091
	loaderEntryFile = "napcat.mjs"
)

var (
	ErrNoSource         = errors.New("群哨消息引擎缺少已验证的安装源")
	ErrMissingQQApp     = errors.New("群哨消息引擎未找到 QQ 客户端")
	ErrMissingQQPackage = errors.New("群哨消息引擎未找到 QQ 入口配置")
	ErrStateNotFound    = errors.New("群哨消息引擎未安装")
	ErrNotRestorable    = errors.New("群哨消息引擎入口不是当前安装写入的状态，无法安全还原")
	ErrMissingBackup    = errors.New("群哨消息引擎缺少 QQ 入口备份")
	ErrQQUpgraded       = errors.New("QQ 已升级，群哨消息引擎已移除；请重新运行安装")
)

// ValidateBundleSource prepares an immutable install source from a directory
// already proven to live inside the host bundle.
func ValidateBundleSource(dir string) (InstallSource, error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return InstallSource{}, fmt.Errorf("读取消息引擎资源失败：%w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return InstallSource{}, errors.New("群哨消息引擎资源无效")
	}
	raw, err := os.ReadFile(filepath.Join(dir, manifestName))
	if err != nil {
		return InstallSource{}, fmt.Errorf("读取消息引擎版本清单失败：%w", err)
	}
	var manifest Manifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return InstallSource{}, fmt.Errorf("解析消息引擎版本清单失败：%w", err)
	}
	if manifest.Schema != stateSchema || manifest.Version == "" ||
		manifest.Digest == "" || manifest.EntryFile != loaderEntryFile {
		return InstallSource{}, errors.New("群哨消息引擎版本清单无效")
	}
	entry, err := os.Lstat(filepath.Join(dir, manifest.EntryFile))
	if err != nil || entry.IsDir() {
		return InstallSource{}, errors.New("群哨消息引擎入口文件缺失")
	}
	return InstallSource{dir: dir, manifest: manifest, version: manifest.Version, digest: manifest.Digest}, nil
}

// Install performs a fresh, idempotent, or upgrade install.
func Install(opts Options) (State, error) { return install(opts) }

// Restore returns QQ to the backup recorded by this installer.
func Restore(paths Paths) (State, error) { return restore(paths) }

// Status reports the current lifecycle state.
func Status(paths Paths) (State, error) { return status(paths) }
