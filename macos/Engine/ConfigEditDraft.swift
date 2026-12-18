import Foundation

/// 设置页的纯表单状态：只把实际变化的字段写进请求，密钥永远不回显、留空不覆盖。
public struct ConfigEditDraft: Equatable, Sendable {
    public var allowGroupsText = ""
    public var sinkGroup = ""
    public var dryRun = true
    public var minConfirmed = 30
    public var targetCount = 400
    public var targetHours = 168
    public var llmProvider = "off"
    public var llmBaseURL = ""
    public var llmModel = ""
    public var llmAPIKey = ""

    public init() {}

    public init(config: ConfigSnapshot) {
        reset(from: config)
    }

    public mutating func reset(from config: ConfigSnapshot) {
        allowGroupsText = config.allowGroups.joined(separator: ", ")
        sinkGroup = config.sinkGroup
        dryRun = config.dryRun
        minConfirmed = config.train.minConfirmed
        targetCount = config.train.targetCount
        targetHours = config.train.targetHours
        llmProvider = config.llm.provider
        llmBaseURL = config.llm.baseURL
        llmModel = config.llm.model
        llmAPIKey = ""
    }

    public mutating func clearSecret() {
        llmAPIKey = ""
    }

    public static func parseGroups(_ text: String) -> [String] {
        text.split { ",， \n\t".contains($0) }
            .map { String($0).trimmingCharacters(in: .whitespaces) }
            .filter { !$0.isEmpty }
    }

    public func buildRequest(
        against config: ConfigSnapshot,
        confirmSink: Bool = false,
        confirmDryRun: Bool = false
    ) -> ConfigPutRequest {
        var request = ConfigPutRequest()
        let groups = Self.parseGroups(allowGroupsText)
        let sink = sinkGroup.trimmingCharacters(in: .whitespacesAndNewlines)
        let provider = llmProvider.trimmingCharacters(in: .whitespacesAndNewlines)
        let baseURL = llmBaseURL.trimmingCharacters(in: .whitespacesAndNewlines)
        let model = llmModel.trimmingCharacters(in: .whitespacesAndNewlines)
        let apiKey = llmAPIKey.trimmingCharacters(in: .whitespacesAndNewlines)

        if groups != config.allowGroups {
            request.allowGroups = groups
        }
        if sink != config.sinkGroup {
            request.sinkGroup = sink
        }
        if dryRun != config.dryRun {
            request.dryRun = dryRun
        }
        if minConfirmed != config.train.minConfirmed {
            request.trainMinConfirmed = minConfirmed
        }
        if targetCount != config.train.targetCount {
            request.trainTargetCount = targetCount
        }
        if targetHours != config.train.targetHours {
            request.trainTargetHours = targetHours
        }
        if provider != config.llm.provider {
            request.llmProvider = provider
        }
        if baseURL != config.llm.baseURL {
            request.llmBaseURL = baseURL
        }
        if model != config.llm.model {
            request.llmModel = model
        }
        if !apiKey.isEmpty {
            request.llmAPIKey = apiKey
        }
        if confirmSink {
            request.confirmSinkChange = true
        }
        if confirmDryRun {
            request.confirmDisableDryRun = true
        }
        return request
    }

    /// 二次确认只加到本次请求快照，不能做成可跨提交复用的表单状态。
    public static func addingConfirmation(
        to request: ConfigPutRequest,
        for code: ServerErrorCode
    ) -> ConfigPutRequest {
        var confirmed = request
        switch code {
        case .confirmSinkChange:
            confirmed.confirmSinkChange = true
        case .confirmDisableDryRun:
            confirmed.confirmDisableDryRun = true
        }
        return confirmed
    }
}
