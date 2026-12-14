import Foundation

/// 首次启动引导的只读检测。
/// status 只暴露协议端令牌与模型密钥是否已配置，绝不回显密钥本身。
public struct SetupGuidance: Equatable, Sendable {
    public enum MissingItem: String, CaseIterable, Sendable {
        case accessToken
        case allowGroups
        case llm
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
        // status 现在只暴露令牌是否已配置，绝不回显令牌本身。
        if !status.sourceHasAccessToken {
            missing.insert(.accessToken)
        }
        if !Self.hasUsableLLM(
            provider: status.llmProvider,
            baseURL: status.llmBaseURL,
            model: status.llmModel,
            hasKey: status.llmHasKey
        ) {
            missing.insert(.llm)
        }
        self.missing = missing
    }

    public var isComplete: Bool { missing.isEmpty }

    /// status 连续拉不到时的兜底。
    ///
    /// 界面按 `setupGuidance == nil` 决定要不要渲染横幅，所以这里绝不能返回 nil
    /// 的等价物：握手成功但 status 一直失败（401 / 超时）时，用户必须还能看到
    /// 「配置未完成」的提示，而不是一个安静的空看板。
    /// 已经拿到过一次真实 status 就保留原值，避免轮询反复把已有横幅打成占位态。
    public static func recovering(from previous: SetupGuidance?) -> SetupGuidance {
        previous ?? SetupGuidance(status: .placeholder)
    }

    public var title: String { "配置未完成" }

    public var detail: String {
        if missing.isEmpty { return "" }
        let names = missing.sorted { $0.sortOrder < $1.sortOrder }.map(\.displayName)
        return "还缺：" + names.joined(separator: "、")
    }

    private static func isSinkPlaceholder(_ value: String) -> Bool {
        SetupWizardDraft.isTemplatePlaceholder(value)
    }

    private static func isGroupPlaceholder(_ value: String) -> Bool {
        SetupWizardDraft.isTemplatePlaceholder(value)
    }

    private static func hasUsableLLM(
        provider: String,
        baseURL: String,
        model: String?,
        hasKey: Bool
    ) -> Bool {
        let modelName = model?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return provider == "openai_compatible" &&
            hasKey &&
            !modelName.isEmpty &&
            SetupWizardDraft.isValidBaseURL(baseURL)
    }
}

extension SetupGuidance.MissingItem {
    var displayName: String {
        switch self {
        case .accessToken: return "协议端访问令牌"
        case .allowGroups: return "监控群白名单"
        case .llm: return "模型服务"
        case .sinkGroup: return "唯一目标群"
        }
    }

    var sortOrder: Int {
        switch self {
        case .accessToken: return 0
        case .allowGroups: return 1
        case .llm: return 2
        case .sinkGroup: return 3
        }
    }
}
