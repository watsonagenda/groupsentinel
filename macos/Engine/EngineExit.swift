import Foundation

/// 引擎非正常退出的呈现信息。
/// 需求 §6 第 3 条要求：引擎进程被 kill 后 10 秒内显示「引擎已退出」并提供重启按钮。
/// 只写「退出码 N」对用户没用——要说明发生了什么、后果是什么、下一步做什么。
public struct EngineExitInfo: Equatable, Sendable {
    /// 标题，例如「引擎已退出」。
    public let title: String
    /// 原因说明（服务端/系统层面的中文原文，不自行编造）。
    public let detail: String
    /// 用户可执行的动作。
    public let actions: [EngineExitAction]

    public init(title: String, detail: String, actions: [EngineExitAction]) {
        self.title = title
        self.detail = detail
        self.actions = actions
    }

    public enum EngineExitAction: String, Equatable, Sendable, CaseIterable {
        case restart = "重启引擎"
        case openLog = "查看引擎日志"
    }
}

public enum EngineExit {
    /// 把退出码翻成用户能懂的一句话。
    /// - 0：正常退出（可能是用户主动停的，或收尾完成）。
    /// - 15 (SIGTERM)：被请求优雅停止，引擎已收尾。
    /// - 9 (SIGKILL)：被强杀，引擎没机会收尾，可能留下伴随进程。
    /// - 2/1：引擎自身报错退出，详情在日志里。
    public static func info(code: Int32) -> EngineExitInfo {
        switch code {
        case 0:
            return EngineExitInfo(
                title: "引擎已退出",
                detail: "引擎正常结束了。重新启动即可恢复看板与转发。",
                actions: [.restart]
            )
        case SIGTERM:
            return EngineExitInfo(
                title: "引擎已退出",
                detail: "引擎已按请求优雅停止，伴随进程已全部收尾。",
                actions: [.restart]
            )
        case SIGKILL:
            return EngineExitInfo(
                title: "引擎已退出",
                detail: "引擎被强制结束，没来得及收尾。可能影响消息引擎连接，建议重启引擎。",
                actions: [.restart, .openLog]
            )
        default:
            return EngineExitInfo(
                title: "引擎已退出（退出码 \(code)）",
                detail: "引擎异常结束了。详情见引擎日志（app-console.log）；多数情况是配置或消息引擎问题。",
                actions: [.restart, .openLog]
            )
        }
    }

    /// `failed` 变体：壳自己没能启动引擎（找不到二进制、启动失败等）。
    /// 这里 message 已经是引擎或系统的原文，原样透出，不包装。
    public static func info(message: String) -> EngineExitInfo {
        let trimmed = message.trimmingCharacters(in: .whitespacesAndNewlines)
        return EngineExitInfo(
            title: "引擎未能启动",
            detail: trimmed.isEmpty ? "引擎启动失败，详情见引擎日志。" : trimmed,
            actions: [.restart, .openLog]
        )
    }
}
