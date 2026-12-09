// Package desktop 提供可选的桌面窗口（把本地管理面板装进原生窗口）。
//
// 默认构建（不带 gui 标签）是占位实现：Available() 返回 false，Run 返回 ErrNotBuilt，
// 保证 Linux/Windows/交叉编译都不受 CGO 与 WebKit 影响。
// 带 `-tags gui` 的 macOS 构建使用系统 WKWebView 打开面板。
package desktop

import "errors"

// Options 是桌面窗口参数。
type Options struct {
	Title  string
	Width  int
	Height int
	// OnTerminate 在系统级退出（Dock 右键退出 / ⌘Q）前同步调用，
	// 用于先完成核心收尾（停止伴随进程）再让系统结束进程。
	OnTerminate func()
}

// ErrNotBuilt 表示当前二进制不含桌面窗口。
var ErrNotBuilt = errors.New("当前版本不含桌面窗口（命令行构建）；请下载 macOS 的「群哨.app」，或改用 qunshao app 在浏览器里使用面板")
