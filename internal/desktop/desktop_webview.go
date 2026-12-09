//go:build gui && darwin

package desktop

import (
	"runtime"

	webview "github.com/webview/webview_go"
)

// Available 报告当前构建是否含桌面窗口。
func Available() bool { return true }

// Run 在原生 WKWebView 窗口中打开管理面板地址；阻塞到窗口关闭。
func Run(url string, opt Options) error {
	// macOS 要求窗口与事件循环跑在主线程：把当前 goroutine 钉在 OS 主线程上。
	runtime.LockOSThread()
	w := webview.New(false) // false = 非调试模式
	defer w.Destroy()

	title := opt.Title
	if title == "" {
		title = "群哨 GroupSentinel"
	}
	w.SetTitle(title)
	width, height := opt.Width, opt.Height
	if width <= 0 {
		width = 1100
	}
	if height <= 0 {
		height = 800
	}
	w.SetSize(width, height, webview.HintNone)
	if opt.OnTerminate != nil {
		installTerminateHook(opt.OnTerminate)
	}
	w.Navigate(url)
	w.Run()
	return nil
}
