import Foundation

/// 首次启动引导（方案 A）的只读检测。
/// 引擎的 `/api/v1/status` 不透出 source.access_token；为了不误报，
/// 只在白名单和唯一目标群都仍是初始模板值时额外提醒协议端令牌。
public struct SetupGuidance: Equatable, Sendable {
    public enum MissingItem: String, CaseIterable, Sendable {
        case accessToken
        case allowGroups
        case sinkGroup
    }

    public let missing: Set<MissingItem>

    public init(status: StatusResponse) {
        var missing = Set<MissingItem>()

        // 白名单：空 = 一个群都监控不了；任一成员还是占位符 = 没填完。
        if status.groups.isEmpty || status.groups.contains(where: Self.isGroupPlaceholder) {
            missing.insert(.allowGroups)
        }
        // 目标群还是占位符。
        if Self.isSinkPlaceholder(status.sinkGroup) {
            missing.insert(.sinkGroup)
        }
        // 访问令牌状态不透出，只在白名单和目标群都还是模板值时一并提醒：
        // 能观察到的两项都没动，基本可以断定整份模板还没编辑过。
        if missing.contains(.allowGroups) && missing.contains(.sinkGroup) {
            missing.insert(.accessToken)
        }
        self.missing = missing
    }

    public var isComplete: Bool { missing.isEmpty }

    public var title: String { "配置未完成" }

    public var detail: String {
        if missing.isEmpty { return "" }
        let names = missing.sorted { $0.sortOrder < $1.sortOrder }.map(\.displayName)
        return "还缺：" + names.joined(separator: "、")
    }

    private static func isSinkPlaceholder(_ value: String) -> Bool {
        value == "REPLACE_WITH_SINK_GROUP"
    }

    private static func isGroupPlaceholder(_ value: String) -> Bool {
        value == "REPLACE_WITH_GROUP_ID"
    }
}

extension SetupGuidance.MissingItem {
    var displayName: String {
        switch self {
        case .accessToken: return "协议端访问令牌"
        case .allowGroups: return "监控群白名单"
        case .sinkGroup: return "唯一目标群"
        }
    }

    var sortOrder: Int {
        switch self {
        case .accessToken: return 0
        case .allowGroups: return 1
        case .sinkGroup: return 2
        }
    }
}
