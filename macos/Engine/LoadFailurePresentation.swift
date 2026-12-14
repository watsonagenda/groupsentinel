import Foundation

/// 页面已有旧数据时，刷新失败应显示非阻塞错误，而不是把旧数据藏起来。
public struct LoadFailurePresentation: Equatable, Sendable {
    public let hasData: Bool
    public let message: String?

    public init(hasData: Bool, message: String?) {
        self.hasData = hasData
        self.message = message?.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    public var inlineMessage: String? {
        guard hasData else { return nil }
        return nonEmptyMessage
    }

    public var blockingMessage: String? {
        guard !hasData else { return nil }
        return nonEmptyMessage
    }

    private var nonEmptyMessage: String? {
        guard let message, !message.isEmpty else { return nil }
        return message
    }
}
