import Foundation

/// 四屏向导的纯状态机。这里不接触 UI，也不做网络请求；
/// 客户端校验只为了给出与引擎一致的提前反馈，最终语义仍由服务端裁决。
public struct SetupWizardDraft: Equatable, Sendable {
    private static let sourceAccessTokenPlaceholder = "REPLACE_WITH_ACCESS_TOKEN"
    private static let defaultLLMBaseURL = "http://127.0.0.1:3425/v1"

    private struct Baseline: Equatable, Sendable {
        var allowGroups: [String] = []
        var sinkGroup = ""
        var dryRun = true
        var llmProvider = "off"
        var llmBaseURL = ""
        var llmModel = ""
        var hasLLMKey = false
        var hasSourceAccessToken = false
    }

    public enum Step: Int, CaseIterable, Sendable {
        case allowGroups = 0
        case sinkAndDryRun
        case llm
        case sourceAccessToken
    }

    public var step: Step = .allowGroups
    public var allowGroupsText = ""
    public var sinkGroup = ""
    public var dryRun = true
    public var llmProvider = "openai_compatible"
    public var llmBaseURL = "http://127.0.0.1:3425/v1"
    public var llmAPIKey = ""
    public var llmModel = ""
    public var sourceAccessToken = ""
    public private(set) var isDeferred = false
    private var loadedFromExistingConfig = false
    private var mustRewriteTemplateGroups = false
    private var baseline = Baseline()

    public init() {}

    /// 用当前运行配置预填，保存时只提交用户实际改过的字段。
    /// 这样为补一项配置打开向导时，不会把未展示的已有值覆盖成默认值。
    public init(status: StatusResponse) {
        let groups = status.groups.filter { !Self.isTemplatePlaceholder($0) }
        let sink = status.sinkGroup.trimmingCharacters(in: .whitespacesAndNewlines)
        let configuredBaseURL = status.llmBaseURL.trimmingCharacters(in: .whitespacesAndNewlines)
        let configuredModel = status.llmModel?
            .trimmingCharacters(in: .whitespacesAndNewlines) ?? ""

        allowGroupsText = groups.joined(separator: ", ")
        sinkGroup = Self.isTemplatePlaceholder(sink) ? "" : sink
        dryRun = status.dryRun
        // 向导只负责把模型服务接通，没有「关闭模型」这个开关，
        // 所以这里必须是 openai_compatible；不能原样预填 status.llmProvider，
        // 否则 provider=off 时第 3 屏会永远卡住，用户连白名单都改不了。
        llmProvider = "openai_compatible"
        llmBaseURL = configuredBaseURL.isEmpty ? Self.defaultLLMBaseURL : configuredBaseURL
        llmModel = configuredModel
        baseline = Baseline(
            allowGroups: allowGroups,
            sinkGroup: sinkGroup,
            dryRun: status.dryRun,
            llmProvider: status.llmProvider,
            llmBaseURL: configuredBaseURL,
            llmModel: configuredModel,
            hasLLMKey: status.llmHasKey,
            hasSourceAccessToken: status.sourceHasAccessToken
        )
        mustRewriteTemplateGroups = status.groups.contains(where: Self.isTemplatePlaceholder)
        loadedFromExistingConfig =
            !groups.isEmpty ||
            !Self.isTemplatePlaceholder(sink) ||
            status.sourceHasAccessToken ||
            status.llmHasKey ||
            !configuredBaseURL.isEmpty ||
            !configuredModel.isEmpty
    }

    public var allowGroups: [String] {
        var seen = Set<String>()
        return allowGroupsText
            .split(whereSeparator: { $0 == "," || $0.isNewline })
            .map { String($0).trimmingCharacters(in: .whitespaces) }
            .filter { !$0.isEmpty && seen.insert($0).inserted }
    }

    public var isReadyToSave: Bool {
        !isDeferred && Step.allCases.allSatisfy { canAdvance(from: $0) }
    }

    public func canAdvance(from step: Step) -> Bool {
        validationMessage(for: step) == nil
    }

    public func validationMessage(for step: Step) -> String? {
        switch step {
        case .allowGroups:
            if allowGroups.isEmpty { return "至少填写一个监控群" }
            if !allowGroups.allSatisfy(Self.isGroupID) {
                return "群号必须是 4–12 位数字"
            }
            return nil
        case .sinkAndDryRun:
            if !Self.isGroupID(sinkGroup) { return "唯一目标群必须是 4–12 位数字" }
            return nil
        case .llm:
            if llmProvider != "openai_compatible" { return "模型 provider 只能是 openai_compatible" }
            let baseURL = llmBaseURL.trimmingCharacters(in: .whitespacesAndNewlines)
            if baseURL.isEmpty {
                return "Base URL 不能为空"
            }
            let apiKey = llmAPIKey.trimmingCharacters(in: .whitespacesAndNewlines)
            if apiKey.isEmpty && !baseline.hasLLMKey {
                return "API Key 不能为空"
            }
            if llmModel.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                return "模型名称不能为空"
            }
            if !Self.isValidBaseURL(baseURL) {
                return "Base URL 必须是 HTTP(S) 地址，且不能带账号、查询或片段"
            }
            return nil
        case .sourceAccessToken:
            let token = sourceAccessToken.trimmingCharacters(in: .whitespacesAndNewlines)
            if token.isEmpty && baseline.hasSourceAccessToken {
                return nil
            }
            if token.caseInsensitiveCompare(Self.sourceAccessTokenPlaceholder) == .orderedSame {
                return "请替换模板里的消息引擎访问令牌"
            }
            if token.utf8.count < 8 || token.utf8.count > 256 ||
                token.contains(where: { $0.isWhitespace || $0.isNewline }) {
                return "消息引擎令牌需为 8–256 个非空白字符"
            }
            return nil
        }
    }

    @discardableResult
    public mutating func advance() -> Bool {
        guard let next = Step(rawValue: step.rawValue + 1), canAdvance(from: step) else {
            return false
        }
        step = next
        return true
    }

    public mutating func deferUntilLater() {
        isDeferred = true
    }

    public mutating func resume() {
        isDeferred = false
    }

    public mutating func clearSecrets() {
        if !llmAPIKey.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            baseline.hasLLMKey = true
        }
        if !sourceAccessToken.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            baseline.hasSourceAccessToken = true
        }
        llmAPIKey = ""
        sourceAccessToken = ""
    }

    public func buildRequest() -> ConfigPutRequest {
        var request = ConfigPutRequest()
        let provider = llmProvider.trimmingCharacters(in: .whitespacesAndNewlines)
        let baseURL = llmBaseURL.trimmingCharacters(in: .whitespacesAndNewlines)
        let model = llmModel.trimmingCharacters(in: .whitespacesAndNewlines)
        let apiKey = llmAPIKey.trimmingCharacters(in: .whitespacesAndNewlines)
        let token = sourceAccessToken.trimmingCharacters(in: .whitespacesAndNewlines)

        if !loadedFromExistingConfig {
            request.allowGroups = allowGroups
            request.sinkGroup = sinkGroup
            request.dryRun = dryRun
            request.llmProvider = provider
            request.llmBaseURL = baseURL
            request.llmAPIKey = llmAPIKey
            request.llmModel = model
            request.sourceAccessToken = sourceAccessToken
            return request
        }

        if mustRewriteTemplateGroups || allowGroups != baseline.allowGroups {
            request.allowGroups = allowGroups
        }
        if sinkGroup != baseline.sinkGroup {
            request.sinkGroup = sinkGroup
        }
        if dryRun != baseline.dryRun {
            request.dryRun = dryRun
        }
        if provider != baseline.llmProvider {
            request.llmProvider = provider
        }
        if baseURL != baseline.llmBaseURL {
            request.llmBaseURL = baseURL
        }
        if model != baseline.llmModel {
            request.llmModel = model
        }
        if !apiKey.isEmpty {
            request.llmAPIKey = apiKey
        }
        if !token.isEmpty {
            request.sourceAccessToken = token
        }
        return request
    }

    private static func isGroupID(_ value: String) -> Bool {
        value.utf8.count >= 4 && value.utf8.count <= 12 &&
            value.utf8.allSatisfy { $0 >= 48 && $0 <= 57 }
    }

    static func isValidBaseURL(_ raw: String) -> Bool {
        let value = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard let components = URLComponents(string: value),
              let scheme = components.scheme?.lowercased(),
              let host = components.host,
              !host.isEmpty,
              components.user == nil,
              components.percentEncodedQuery == nil,
              components.fragment == nil,
              scheme == "http" || scheme == "https"
        else { return false }
        return true
    }

    static func isTemplatePlaceholder(_ raw: String) -> Bool {
        let value = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        return value.isEmpty || value.uppercased().hasPrefix("REPLACE_")
    }
}
