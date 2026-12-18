import SwiftUI
import QunshaoDesign

/// 旧数据仍然可用时，在内容上方显示刷新错误；不清空已显示的数据。
struct RefreshErrorBanner: View {
    let message: String
    let onRetry: () -> Void

    var body: some View {
        StatusNotice(
            level: .warning,
            title: "刷新失败",
            message: message,
            actionTitle: "重试",
            action: onRetry
        )
        .padding(.horizontal, Spacing.l)
        .padding(.vertical, Spacing.m)
    }
}
