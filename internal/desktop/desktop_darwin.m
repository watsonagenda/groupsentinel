// 监听 NSApplicationWillTerminateNotification：
// 用户从 Dock 右键「退出」或按 ⌘Q 时，系统默认直接结束进程、不会走窗口关闭的
// 返回路径；这里在终止通知里同步调用 Go 侧回调，先让监督器停掉伴随进程再退出。
// （普通关闭窗口走 webview.Run 返回路径，不需要该钩子。）

#import <Cocoa/Cocoa.h>

static void (*qsTerminateFn)(void) = NULL;

void qsSetTerminateFn(void (*fn)(void)) { qsTerminateFn = fn; }

@interface QSTerminateHandler : NSObject
@end

@implementation QSTerminateHandler
- (void)willTerminate:(NSNotification *)note {
	if (qsTerminateFn) {
		qsTerminateFn();
	}
}
@end

void qsInstallTerminateHook(void) {
	static QSTerminateHandler *handler = nil;
	if (handler == nil) {
		handler = [[QSTerminateHandler alloc] init];
		[[NSNotificationCenter defaultCenter] addObserver:handler
		                                         selector:@selector(willTerminate:)
		                                             name:NSApplicationWillTerminateNotification
		                                           object:nil];
	}
}

extern void qsGoTerminate(void);
void qsWireTerminate(void) { qsSetTerminateFn(qsGoTerminate); }
