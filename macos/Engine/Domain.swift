import Foundation

// 领域词汇表：与服务端字符串一一对应，UI 与模型层都只引用这里，避免散落字面量。

/// 卡片所在泳道。rawValue 与服务端 `lane` 完全一致。
/// 注意：`defer` 是 Swift 关键字，枚举里直接写成带下划线的名字，rawValue 仍是 "defer"。
public enum Lane: String, CaseIterable, Sendable, Codable {
    case forward
    case digest
    case ignore
    case deferred = "defer"
}

/// 卡片状态。rawValue 与服务端 `state` 一致。
public enum CardState: String, Sendable, Codable {
    case pending
    case suggested
    case confirmed
}

/// 活动类型（v0.4）。未知值一律落到 `.other` 之外的 `nil`（见 Models 的容错解码）。
public enum ActivityKind: String, Sendable, Codable {
    case directClaim = "direct_claim"
    case keywordSearch = "keyword_search"
    case reservation
    case checkin
    case complexSpend = "complex_spend"
    case other
}

/// 参与成本。
public enum Effort: String, Sendable, Codable {
    case low, medium, high
}

/// 服务端错误码：配置类需要二次确认。
public enum ServerErrorCode: String, Sendable, Codable {
    case confirmSinkChange = "confirm_sink_change"
    case confirmDisableDryRun = "confirm_disable_dry_run"
}

/// 泳道中文名，与 `cards.js` 的现有文案保持一致（迁移途中不发明新文案）。
public enum LaneText {
    public static func name(_ lane: Lane) -> String {
        switch lane {
        case .forward: return "立刻转发"
        case .digest:  return "进日报"
        case .ignore:  return "忽略"
        case .deferred: return "待定"
        }
    }
}

/// 规则类型中文名，与 page_rules.js 的 kindMap 一致。
public enum RuleKindText {
    public static func name(_ kind: String) -> String {
        switch kind {
        case "hint": return "提示"
        case "drop": return "丢弃"
        case "keep": return "关注"
        default: return kind
        }
    }
}

/// 规则来源中文名，与 page_rules.js 的 sourceCN 一致。
public enum RuleSourceText {
    public static func name(_ source: String) -> String {
        switch source {
        case "config": return "配置文件"
        case "command": return "群命令"
        case "analysis": return "分析生成"
        case "webui": return "手动创建"
        case "assistant": return "助理整理"
        case "legacy": return "旧版"
        default: return source
        }
    }
}
