//go:build darwin

package desktop

/*
#cgo darwin LDFLAGS: -framework Cocoa
void qsInstallTerminateHook(void);
void qsWireTerminate(void);
*/
import "C"

var terminateFn func()

// qsGoTerminate 由 ObjC 的 NSApplicationWillTerminateNotification 观察者回调，
// 在系统结束进程前同步执行核心收尾（取消上下文 → StopAll）。
//
//export qsGoTerminate
func qsGoTerminate() {
	if fn := terminateFn; fn != nil {
		fn()
	}
}

func installTerminateHook(fn func()) {
	terminateFn = fn
	C.qsWireTerminate()
	C.qsInstallTerminateHook()
}
