import Foundation

// 第 4 步：训练 / 分析 / 规则 / 助理的服务端 DTO 镜像。
// 服务端字段只加不改；缺失字段给安全默认值，未知字段忽略。

private func decodeText<K: CodingKey>(_ c: KeyedDecodingContainer<K>, _ key: K) -> String {
    (try? c.decode(String.self, forKey: key)) ?? ""
}

private func decodeOptionalText<K: CodingKey>(_ c: KeyedDecodingContainer<K>, _ key: K) -> String? {
    try? c.decodeIfPresent(String.self, forKey: key)
}

private func decodeInt<K: CodingKey>(_ c: KeyedDecodingContainer<K>, _ key: K) -> Int {
    (try? c.decode(Int.self, forKey: key)) ?? 0
}

private func decodeInt64<K: CodingKey>(_ c: KeyedDecodingContainer<K>, _ key: K) -> Int64 {
    (try? c.decode(Int64.self, forKey: key)) ?? 0
}

private func decodeBool<K: CodingKey>(_ c: KeyedDecodingContainer<K>, _ key: K) -> Bool {
    (try? c.decode(Bool.self, forKey: key)) ?? false
}

private func decodeOptionalBool<K: CodingKey>(_ c: KeyedDecodingContainer<K>, _ key: K) -> Bool? {
    try? c.decodeIfPresent(Bool.self, forKey: key)
}

// MARK: - /api/v1/train

public struct TrainStatus: Decodable, Sendable {
    public let session: TrainSession?
    public let collected: Int

    enum CodingKeys: String, CodingKey { case session, collected }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        session = try? c.decodeIfPresent(TrainSession.self, forKey: .session)
        collected = decodeInt(c, .collected)
    }

    /// 供 App 层初始化视图状态；解码后的空响应安全默认为 0 / nil。
    public static let empty = TrainStatus()

    /// 采样或分析仍在后台推进时，界面必须继续轮询，不能依赖一次刷新恰好成功。
    public var isActive: Bool {
        session?.status == "collecting" || session?.status == "analyzing"
    }

    init(session: TrainSession? = nil, collected: Int = 0) {
        self.session = session
        self.collected = collected
    }
}

public struct TrainingPollingState: Sendable {
    public private(set) var status: TrainStatus

    public init(status: TrainStatus = .empty) {
        self.status = status
    }

    public mutating func startAccepted(_ status: TrainStatus) {
        self.status = status
    }

    public mutating func refreshSucceeded(_ status: TrainStatus) {
        self.status = status
    }

    public mutating func refreshFailed() {}

    public var needsPolling: Bool {
        status.isActive
    }
}

public struct TrainSession: Decodable, Sendable, Identifiable {
    public let id: String
    public let status: String
    public let startSeq: Int64
    public let endSeq: Int64
    public let targetCount: Int
    public let targetHours: Int
    public let startedAt: Int64
    public let stoppedAt: Int64

    enum CodingKeys: String, CodingKey {
        case id, status
        case startSeq = "start_seq"
        case endSeq = "end_seq"
        case targetCount = "target_count"
        case targetHours = "target_hours"
        case startedAt = "started_at"
        case stoppedAt = "stopped_at"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = decodeText(c, .id)
        status = decodeText(c, .status)
        startSeq = decodeInt64(c, .startSeq)
        endSeq = decodeInt64(c, .endSeq)
        targetCount = decodeInt(c, .targetCount)
        targetHours = decodeInt(c, .targetHours)
        startedAt = decodeInt64(c, .startedAt)
        stoppedAt = decodeInt64(c, .stoppedAt)
    }
}

public struct TrainStartRequest: Encodable, Sendable {
    public var targetCount: Int
    public var targetHours: Int

    enum CodingKeys: String, CodingKey {
        case targetCount = "target_count"
        case targetHours = "target_hours"
    }

    public init(targetCount: Int, targetHours: Int) {
        self.targetCount = targetCount
        self.targetHours = targetHours
    }
}

// MARK: - /api/v1/analysis

public struct AnalysisStatus: Decodable, Sendable {
    public let job: AnalysisJob?
    public let latest: AnalysisSummary?

    enum CodingKeys: String, CodingKey { case job, latest }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        job = try? c.decodeIfPresent(AnalysisJob.self, forKey: .job)
        latest = try? c.decodeIfPresent(AnalysisSummary.self, forKey: .latest)
    }

    /// 供 App 层初始化视图状态；解码后的空响应安全默认为 0 / nil。
    public static let empty = AnalysisStatus()

    init(job: AnalysisJob? = nil, latest: AnalysisSummary? = nil) {
        self.job = job
        self.latest = latest
    }
}

public struct AnalysisJob: Decodable, Sendable {
    public let id: String
    public let status: String
    public let error: String
    public let startedAt: Int64
    public let finishedAt: Int64
    public let analysisID: String

    enum CodingKeys: String, CodingKey {
        case id, status, error
        case startedAt = "started_at"
        case finishedAt = "finished_at"
        case analysisID = "analysis_id"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = decodeText(c, .id)
        status = decodeText(c, .status)
        error = decodeText(c, .error)
        startedAt = decodeInt64(c, .startedAt)
        finishedAt = decodeInt64(c, .finishedAt)
        analysisID = decodeText(c, .analysisID)
    }
}

public struct AnalysisSummary: Decodable, Sendable, Identifiable {
    public let id: String
    public let createdAt: Int64
    public let accepted: Bool
    public let inputCount: Int
    public let ruleCount: Int
    public let hasProfile: Bool
    public let sessionID: String

    enum CodingKeys: String, CodingKey {
        case id
        case createdAt = "created_at"
        case accepted
        case inputCount = "input_count"
        case ruleCount = "rule_count"
        case hasProfile = "has_profile"
        case sessionID = "session_id"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = decodeText(c, .id)
        createdAt = decodeInt64(c, .createdAt)
        accepted = decodeBool(c, .accepted)
        inputCount = decodeInt(c, .inputCount)
        ruleCount = decodeInt(c, .ruleCount)
        hasProfile = decodeBool(c, .hasProfile)
        sessionID = decodeText(c, .sessionID)
    }
}

public struct AnalysisExample: Decodable, Sendable {
    public let seq: Int64
    public let text: String
    public let label: String
    public let note: String

    enum CodingKeys: String, CodingKey { case seq, text, label, note }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        seq = decodeInt64(c, .seq)
        text = decodeText(c, .text)
        label = decodeText(c, .label)
        note = decodeText(c, .note)
    }
}

public struct AnalysisRecord: Decodable, Sendable, Identifiable {
    public let id: String
    public let sessionID: String
    public let createdAt: Int64
    public let model: String
    public let profile: String
    public let rules: [RuleRecord]
    public let examples: [AnalysisExample]
    public let inputSeqs: [Int64]
    public let inputCount: Int
    public let raw: String
    public let accepted: Bool
    public let acceptedAt: Int64

    enum CodingKeys: String, CodingKey {
        case id
        case sessionID = "session_id"
        case createdAt = "created_at"
        case model, profile, rules, examples
        case inputSeqs = "input_seqs"
        case inputCount = "input_count"
        case raw, accepted
        case acceptedAt = "accepted_at"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = decodeText(c, .id)
        sessionID = decodeText(c, .sessionID)
        createdAt = decodeInt64(c, .createdAt)
        model = decodeText(c, .model)
        profile = decodeText(c, .profile)
        rules = (try? c.decode([RuleRecord].self, forKey: .rules)) ?? []
        examples = (try? c.decode([AnalysisExample].self, forKey: .examples)) ?? []
        inputSeqs = (try? c.decode([Int64].self, forKey: .inputSeqs)) ?? []
        inputCount = decodeInt(c, .inputCount)
        raw = decodeText(c, .raw)
        accepted = decodeBool(c, .accepted)
        acceptedAt = decodeInt64(c, .acceptedAt)
    }
}

public struct AnalysisStartRequest: Encodable, Sendable {
    public var sessionID: String?

    enum CodingKeys: String, CodingKey {
        case sessionID = "session_id"
    }

    public init(sessionID: String? = nil) {
        self.sessionID = sessionID
    }
}

public struct AnalysisStartAck: Decodable, Sendable {
    public let job: AnalysisJob?
    public let train: TrainStatus?

    enum CodingKeys: String, CodingKey { case job, train }

    public var started: Bool {
        job?.status == "running"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        job = try? c.decodeIfPresent(AnalysisJob.self, forKey: .job)
        train = try? c.decodeIfPresent(TrainStatus.self, forKey: .train)
    }
}

public struct AnalysisPollingState: Sendable {
    public private(set) var status: AnalysisStatus
    public private(set) var startPending: Bool

    public init(status: AnalysisStatus = .empty, startPending: Bool = false) {
        self.status = status
        self.startPending = startPending
    }

    public mutating func startAccepted(_ ack: AnalysisStartAck) {
        startPending = ack.started
    }

    public mutating func refreshSucceeded(_ status: AnalysisStatus) {
        self.status = status
        startPending = false
    }

    public mutating func refreshFailed() {}

    public var needsPolling: Bool {
        needsPolling(for: status)
    }

    public func needsPolling(for status: AnalysisStatus) -> Bool {
        startPending || status.job?.status == "running"
    }
}

public struct AnalysisAcceptRequest: Encodable, Sendable {
    public var applyProfile: Bool
    public var ruleIdxs: [Int]
    public var enable: Bool
    public var sessionID: String

    enum CodingKeys: String, CodingKey {
        case applyProfile = "apply_profile"
        case ruleIdxs = "rule_idxs"
        case enable
        case sessionID = "session_id"
    }

    public init(applyProfile: Bool, ruleIdxs: [Int], enable: Bool, sessionID: String) {
        self.applyProfile = applyProfile
        self.ruleIdxs = ruleIdxs
        self.enable = enable
        self.sessionID = sessionID
    }
}

public struct AnalysisAcceptAck: Decodable, Sendable {
    public let profileSaved: Bool
    public let rulesCreated: [RuleRecord]
    public let train: TrainStatus?

    enum CodingKeys: String, CodingKey {
        case profileSaved = "profile_saved"
        case rulesCreated = "rules_created"
        case train
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        profileSaved = decodeBool(c, .profileSaved)
        rulesCreated = (try? c.decode([RuleRecord].self, forKey: .rulesCreated)) ?? []
        train = try? c.decodeIfPresent(TrainStatus.self, forKey: .train)
    }
}

// MARK: - /api/v1/rules

public struct RulesResponse: Decodable, Sendable {
    public let rules: [RuleRecord]

    enum CodingKeys: String, CodingKey { case rules }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        rules = (try? c.decode([RuleRecord].self, forKey: .rules)) ?? []
    }
}

public struct RuleRecord: Decodable, Sendable, Identifiable {
    public let id: String
    public let kind: String
    public let pattern: String
    public let title: String
    public let description: String
    public let condition: String
    public let exception: String
    public let scope: String
    public let source: String
    public let examples: [String]
    public let disabled: Bool
    public let deleted: Bool
    public let ts: Int64
    public let invalid: Bool

    enum CodingKeys: String, CodingKey {
        case id, kind, pattern, title, description, condition, exception
        case scope, source, examples, disabled, deleted, ts, invalid
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = decodeText(c, .id)
        kind = decodeText(c, .kind)
        pattern = decodeText(c, .pattern)
        title = decodeText(c, .title)
        description = decodeText(c, .description)
        condition = decodeText(c, .condition)
        exception = decodeText(c, .exception)
        scope = decodeText(c, .scope)
        source = decodeText(c, .source)
        examples = (try? c.decode([String].self, forKey: .examples)) ?? []
        disabled = decodeBool(c, .disabled)
        deleted = decodeBool(c, .deleted)
        ts = decodeInt64(c, .ts)
        invalid = decodeBool(c, .invalid)
    }
}

public struct RuleCreateRequest: Encodable, Sendable {
    public var kind: String
    public var title: String
    public var description: String
    public var condition: String
    public var exception: String
    public var pattern: String
    public var scope: String
    public var examples: [String]?
    public var disabled: Bool?

    enum CodingKeys: String, CodingKey {
        case kind, title, description, condition, exception
        case pattern, scope, examples, disabled
    }

    public init(kind: String, title: String, description: String,
                condition: String, exception: String, pattern: String,
                scope: String = "*", examples: [String]? = nil, disabled: Bool? = nil) {
        self.kind = kind
        self.title = title
        self.description = description
        self.condition = condition
        self.exception = exception
        self.pattern = pattern
        self.scope = scope.isEmpty ? "*" : scope
        self.examples = examples
        self.disabled = disabled
    }
}

/// 更新是全指针字段；只发用户真正改过的字段。
public struct RuleUpdateRequest: Encodable, Sendable {
    public var title: String?
    public var description: String?
    public var condition: String?
    public var exception: String?
    public var pattern: String?
    public var scope: String?
    public var disabled: Bool?

    public init() {}
}

public struct RuleMutationAck: Decodable, Sendable {
    public let rule: RuleRecord?

    enum CodingKeys: String, CodingKey { case rule }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        rule = try? c.decodeIfPresent(RuleRecord.self, forKey: .rule)
    }
}

public struct RuleDeleteAck: Decodable, Sendable {
    public let ok: Bool

    enum CodingKeys: String, CodingKey { case ok }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        ok = decodeBool(c, .ok)
    }
}

public struct RuleReplayRequest: Encodable, Sendable {
    public var ruleIDs: [String]
    public var sampleLimit: Int?

    enum CodingKeys: String, CodingKey {
        case ruleIDs = "rule_ids"
        case sampleLimit = "sample_limit"
    }

    public init(ruleIDs: [String], sampleLimit: Int? = nil) {
        self.ruleIDs = ruleIDs
        self.sampleLimit = sampleLimit
    }
}

public struct RuleReplaySample: Decodable, Sendable {
    public let seq: Int64
    public let text: String
    public let labelImportance: Int

    enum CodingKeys: String, CodingKey {
        case seq, text
        case labelImportance = "label_importance"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        seq = decodeInt64(c, .seq)
        text = decodeText(c, .text)
        labelImportance = decodeInt(c, .labelImportance)
    }
}

public struct RuleReplayResult: Decodable, Sendable {
    public let source: String
    public let kind: String
    public let title: String
    public let replayable: Bool
    public let hits: Int
    public let hitPositive: Int
    public let hitNegative: Int
    public let precision: Double
    public let coverage: Double
    public let hitSamples: [RuleReplaySample]
    public let falsePositiveSamples: [RuleReplaySample]
    public let warnings: [String]

    enum CodingKeys: String, CodingKey {
        case source, kind, title, replayable, hits
        case hitPositive = "hit_positive"
        case hitNegative = "hit_negative"
        case precision, coverage
        case hitSamples = "hit_samples"
        case falsePositiveSamples = "false_positive_samples"
        case warnings
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        source = decodeText(c, .source)
        kind = decodeText(c, .kind)
        title = decodeText(c, .title)
        replayable = decodeBool(c, .replayable)
        hits = decodeInt(c, .hits)
        hitPositive = decodeInt(c, .hitPositive)
        hitNegative = decodeInt(c, .hitNegative)
        precision = (try? c.decode(Double.self, forKey: .precision)) ?? 0
        coverage = (try? c.decode(Double.self, forKey: .coverage)) ?? 0
        hitSamples = (try? c.decode([RuleReplaySample].self, forKey: .hitSamples)) ?? []
        falsePositiveSamples = (try? c.decode([RuleReplaySample].self, forKey: .falsePositiveSamples)) ?? []
        warnings = (try? c.decode([String].self, forKey: .warnings)) ?? []
    }
}

public struct RuleReplayResponse: Decodable, Sendable {
    public let results: [RuleReplayResult]

    enum CodingKeys: String, CodingKey { case results }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        results = (try? c.decode([RuleReplayResult].self, forKey: .results)) ?? []
    }
}

// MARK: - /api/v1/assistant/draft

public struct AssistantDraftRequest: Encodable, Sendable {
    public var explanation: String
    public var cardSeqs: [Int64]

    enum CodingKeys: String, CodingKey {
        case explanation
        case cardSeqs = "card_seqs"
    }

    public init(explanation: String, cardSeqs: [Int64] = []) {
        self.explanation = explanation
        self.cardSeqs = cardSeqs
    }
}

public struct AssistantDraftResponse: Decodable, Sendable {
    public let reply: String
    public let proposals: [RuleRecord]
    public let disclaimer: String

    enum CodingKeys: String, CodingKey { case reply, proposals, disclaimer }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        reply = decodeText(c, .reply)
        proposals = (try? c.decode([RuleRecord].self, forKey: .proposals)) ?? []
        disclaimer = decodeText(c, .disclaimer)
    }
}
