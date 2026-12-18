package msgengine

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// OneBotConfigPath returns NapCat's default connection-config location.
// The managed payload runs inside QQ's sandboxed container, so its per-user
// NapCat state is relative to that container rather than the real home.
func OneBotConfigPath(p Paths) string {
	root := p.ContainerDir
	if root == "" {
		home := p.HomeDir
		if home == "" {
			home, _ = os.UserHomeDir()
		}
		root = filepath.Join(home, "Library", "Containers", "com.tencent.qq", "Data")
	}
	return filepath.Join(root, "Library", "Application Support", "QQ", "NapCat", "config", onebotName)
}

// OneBotConfigFor returns the reverse-WebSocket payload used by the installed engine.
func OneBotConfigFor(cfg Config, listenHost string, listenPort int) (OneBotConfig, error) {
	host := strings.TrimSpace(cfg.Host)
	if host == "" {
		host = defaultHost
	}
	if listenHost == "" {
		listenHost = defaultHost
	}
	if listenPort <= 0 || listenPort > 65535 {
		return OneBotConfig{}, errors.New("群哨消息引擎监听端口无效")
	}
	if strings.TrimSpace(cfg.Token) == "" {
		return OneBotConfig{}, errors.New("群哨消息引擎缺少访问令牌")
	}
	if strings.ContainsAny(cfg.Token, " \t\r\n") {
		return OneBotConfig{}, errors.New("群哨消息引擎访问令牌不能包含空白")
	}
	if !isLoopbackHost(host) || !isLoopbackHost(listenHost) {
		return OneBotConfig{}, errors.New("群哨消息引擎只支持本机监听地址")
	}
	if !loopbackEqual(host, listenHost) {
		return OneBotConfig{}, errors.New("群哨消息引擎监听地址与本机连接地址不一致")
	}
	rawURL := fmt.Sprintf("ws://%s:%d", listenHost, listenPort)
	u, err := url.Parse(rawURL)
	if err != nil {
		return OneBotConfig{}, err
	}
	value := OneBotConfig{
		Timeout: OneBotTimeout{
			BaseTimeout:       10000,
			UploadSpeedKBps:   256,
			DownloadSpeedKBps: 256,
			MaxTimeout:        1800000,
		},
	}
	value.Network.WebSocketClients = []WebSocketClient{{
		Name:              "qunshao",
		Enable:            true,
		URL:               u.String(),
		MessagePostFormat: "array",
		ReconnectInterval: 5000,
		Token:             cfg.Token,
		HeartInterval:     30000,
		VerifyCertificate: true,
	}}
	return value, nil
}

func ReadOneBotConfig(path string) (OneBotConfig, error) {
	var value OneBotConfig
	raw, err := os.ReadFile(path)
	if err != nil {
		return value, err
	}
	if err := json.Unmarshal(raw, &value); err != nil {
		return value, fmt.Errorf("解析消息引擎连接配置失败：%w", err)
	}
	if len(value.Network.WebSocketClients) != 1 {
		return value, errors.New("消息引擎连接配置必须只包含一条反向 WS 连接")
	}
	client := value.Network.WebSocketClients[0]
	if !client.Enable || strings.TrimSpace(client.Token) == "" || !strings.HasPrefix(client.URL, "ws://127.0.0.1:") {
		return value, errors.New("消息引擎连接配置无效")
	}
	return value, nil
}

func WriteOneBotConfig(path string, value OneBotConfig) error {
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return writeFileAtomic(path, raw, 0o600)
}

func isLoopbackHost(host string) bool {
	h := strings.Trim(strings.ToLower(strings.TrimSpace(host)), "[]")
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

func loopbackEqual(a, b string) bool {
	na := strings.Trim(strings.ToLower(strings.TrimSpace(a)), "[]")
	nb := strings.Trim(strings.ToLower(strings.TrimSpace(b)), "[]")
	if na == "localhost" {
		na = "127.0.0.1"
	}
	if nb == "localhost" {
		nb = "127.0.0.1"
	}
	return na == nb
}
