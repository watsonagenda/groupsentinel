import Foundation

/// 首次启动引导（方案 A）的只读检测。
/// 引擎的 `/api/v1/status` 不透出 source.access_token；为了不误报，
/// 只有白名单和唯一目标群都仍是初始模板占位符时，才认定这是未编辑模板，
/// 并同时提醒用户去 config.yaml 填协议端令牌。
public struct SetupGuidance: Equatable, Sendable {
    public enum MissingItem: String, CaseIterable, Sendable {
        case accessToken
        case allowGroups
        case sinkGroup
    }

    public let missing: Set<MissingItem>

    public init(status: StatusResponse) {
        let sinkIsTemplate = Self.isSinkPlaceholder(status.sinkGroup)
        let allowlistIsTemplate = Self.isAllowlistTemplate(status.groups)

        if sinkIsTemplate && allowlistIsTemplate {
            missing = [.accessToken, .allowGroups, .sinkGroup]
        } else {
            var missing = Set<MissingItem>()
            if sinkIsTemplate { missing.insert(.sinkGroup) }
            if allowlistIsTemplate || status.groups.isEmpty {
                missing.insert(.allowGroups)
            }
            self.missing = missing
        }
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

    private static func isAllowlistTemplate(_ groups: [String]) -> Bool {
        !groups.isEmpty && groups.allSatisfy { $0 == "REPLACE_WITH_GROUP_ID" }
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
