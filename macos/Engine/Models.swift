import Foundation

// 服务端 DTO 的 Swift 镜像。
// 纪律：服务端字段只加不改；这里所有字段都必须可选或有默认值，
// 未知字段一律忽略（Codable 默认行为），缺失字段不得解码失败。

// MARK: - /api/v1/status

public struct StatusResponse: Decodable, Sendable {
    public let version: String
    public let uptimeSeconds: Int64
    public let sourceConnected: Bool
    public let sourceHasAccessToken: Bool
    public let dropped: Int64
    public let dryRun: Bool
    public let sinkGroup: String
    public let groups: [String]
    public let counts: Counts
    public let pending: Int
    public let llmProvider: String
    public let llmBaseURL: String
    public let llmModel: String?
    public let llmHasKey: Bool
    public let webUIHost: String
    public let webUIPort: Int
    public let train: TrainView
    public let profile: String
    public let app: JSONValue?

    public struct Counts: Decodable, Sendable {
        public let total: Int
        public let immediate: Int
        public let digest: Int
        public let ignored: Int
    }

    public struct TrainView: Decodable, Sendable {
        public let collected: Int

        public init(collected: Int) {
            self.collected = collected
        }
    }

    enum CodingKeys: String, CodingKey {
        case version
        case uptimeSeconds = "uptime_seconds"
        case sourceConnected = "source_connected"
        case sourceHasAccessToken = "source_has_access_token"
        case dropped, dryRun = "dry_run"
        case sinkGroup = "sink_group"
        case groups, counts, pending
        case llmProvider = "llm_provider"
        case llmBaseURL = "llm_base_url"
        case llmModel = "llm_model"
        case llmHasKey = "llm_has_key"
        case webUIHost = "webui_host"
        case webUIPort = "webui_port"
        case train, profile, app
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        version = (try? c.decode(String.self, forKey: .version)) ?? ""
        uptimeSeconds = (try? c.decode(Int64.self, forKey: .uptimeSeconds)) ?? 0
        sourceConnected = (try? c.decode(Bool.self, forKey: .sourceConnected)) ?? false
        sourceHasAccessToken = (try? c.decode(Bool.self, forKey: .sourceHasAccessToken)) ?? false
        dropped = (try? c.decode(Int64.self, forKey: .dropped)) ?? 0
        dryRun = (try? c.decode(Bool.self, forKey: .dryRun)) ?? true
        sinkGroup = (try? c.decode(String.self, forKey: .sinkGroup)) ?? ""
        groups = (try? c.decode([String].self, forKey: .groups)) ?? []
        counts = (try? c.decode(Counts.self, forKey: .counts)) ?? Counts.empty
        pending = (try? c.decode(Int.self, forKey: .pending)) ?? 0
        llmProvider = (try? c.decode(String.self, forKey: .llmProvider)) ?? "off"
        llmBaseURL = (try? c.decode(String.self, forKey: .llmBaseURL)) ?? ""
        llmModel = try? c.decodeIfPresent(String.self, forKey: .llmModel)
        llmHasKey = (try? c.decode(Bool.self, forKey: .llmHasKey)) ?? false
        webUIHost = (try? c.decode(String.self, forKey: .webUIHost)) ?? "127.0.0.1"
        webUIPort = (try? c.decode(Int.self, forKey: .webUIPort)) ?? 0
        train = (try? c.decode(TrainView.self, forKey: .train)) ?? TrainView(collected: 0)
        profile = (try? c.decode(String.self, forKey: .profile)) ?? ""
        app = try? c.decodeIfPresent(JSONValue.self, forKey: .app)
    }

    // 供测试构造空值。
    private init() {
        version = ""; uptimeSeconds = 0; sourceConnected = false; dropped = 0
        sourceHasAccessToken = false
        dryRun = true; sinkGroup = ""; groups = []; counts = .empty; pending = 0
        llmProvider = "off"; llmBaseURL = ""; llmModel = nil; llmHasKey = false
        webUIHost = "127.0.0.1"
        webUIPort = 0; train = TrainView(collected: 0); profile = ""; app = nil
    }

    public static let empty = StatusResponse()

    /// 仅供测试和调用方显式构造占位状态；不得用于把请求失败解释成首次启动。
    public static let placeholder = StatusResponse(
        version: "",
        sourceConnected: false,
        dryRun: true,
        sinkGroup: "REPLACE_WITH_SINK_GROUP",
        groups: ["REPLACE_WITH_GROUP_ID"],
        llmProvider: "off"
    )

    /// 常规成员初始化器；status 请求失败不得用它推断首次启动。
    public init(
        version: String,
        uptimeSeconds: Int64 = 0,
        sourceConnected: Bool,
        sourceHasAccessToken: Bool = false,
        dropped: Int64 = 0,
        dryRun: Bool,
        sinkGroup: String,
        groups: [String],
        counts: Counts = .empty,
        pending: Int = 0,
        llmProvider: String,
        llmBaseURL: String = "",
        llmModel: String? = nil,
        llmHasKey: Bool = false,
        webUIHost: String = "127.0.0.1",
        webUIPort: Int = 0,
        train: TrainView = TrainView(collected: 0),
        profile: String = "",
        app: JSONValue? = nil
    ) {
        self.version = version
        self.uptimeSeconds = uptimeSeconds
        self.sourceConnected = sourceConnected
        self.sourceHasAccessToken = sourceHasAccessToken
        self.dropped = dropped
        self.dryRun = dryRun
        self.sinkGroup = sinkGroup
        self.groups = groups
        self.counts = counts
        self.pending = pending
        self.llmProvider = llmProvider
        self.llmBaseURL = llmBaseURL
        self.llmModel = llmModel
        self.llmHasKey = llmHasKey
        self.webUIHost = webUIHost
        self.webUIPort = webUIPort
        self.train = train
        self.profile = profile
        self.app = app
    }
}

extension StatusResponse.Counts {
    public static let empty = StatusResponse.Counts(total: 0, immediate: 0, digest: 0, ignored: 0)
}

// MARK: - /api/v1/cards

public struct CardsResponse: Decodable, Sendable {
    public let cards: [Card]
    public let laneCounts: [String: Int]

    enum CodingKeys: String, CodingKey {
        case cards
        case laneCounts = "lane_counts"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        cards = (try? c.decode([Card].self, forKey: .cards)) ?? []
        laneCounts = (try? c.decode([String: Int].self, forKey: .laneCounts)) ?? [:]
    }
}

public struct Card: Decodable, Sendable, Identifiable {
    public var id: Int64 { seq }
    public let seq: Int64
    public let text: String
    public let groupID: String?
    public let groupName: String?
    public let senderID: String?
    public let senderName: String?
    public let atMe: Bool
    public let ts: Int64
    public let trainSession: String?
    public let lane: Lane
    public let state: CardState
    public let importance: Int
    public let suggestedLane: Lane?
    public let suggestedImportance: Int
    public let category: String?
    public let reason: String?
    public let uncertain: Bool
    public let confidence: Double
    public let verdictBy: String?
    public let note: String?
    public let labelBy: String?
    public let activityKind: ActivityKind?
    public let effort: Effort?
    public let fragment: Bool
    public let verifyStatus: String?
    public let verifyNote: String?

    /// 需求 §6 第 4 条：只要模型或人工留下过判定痕迹，界面就要显示这一行。
    /// 不能只看 category/reason：模型可能返回 uncertain=true 但两个文本字段都为空。
    public var hasVisibleJudgement: Bool {
        let hasCategory = !(category ?? "").isEmpty
        let hasReason = !(reason ?? "").isEmpty
        let hasSource = !(verdictBy ?? "").isEmpty
        return uncertain || hasCategory || hasReason || hasSource
    }

    enum CodingKeys: String, CodingKey {
        case seq, text
        case groupID = "group_id"
        case groupName = "group_name"
        case senderID = "sender_id"
        case senderName = "sender_name"
        case atMe = "at_me"
        case ts
        case trainSession = "train_session"
        case lane, state, importance
        case suggestedLane = "suggested_lane"
        case suggestedImportance = "suggested_importance"
        case category, reason, uncertain, confidence
        case verdictBy = "verdict_by"
        case note
        case labelBy = "label_by"
        case activityKind = "activity_kind"
        case effort, fragment
        case verifyStatus = "verify_status"
        case verifyNote = "verify_note"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        seq = (try? c.decode(Int64.self, forKey: .seq)) ?? 0
        text = (try? c.decode(String.self, forKey: .text)) ?? ""
        groupID = try? c.decodeIfPresent(String.self, forKey: .groupID)
        groupName = try? c.decodeIfPresent(String.self, forKey: .groupName)
        senderID = try? c.decodeIfPresent(String.self, forKey: .senderID)
        senderName = try? c.decodeIfPresent(String.self, forKey: .senderName)
        atMe = (try? c.decode(Bool.self, forKey: .atMe)) ?? false
        ts = (try? c.decode(Int64.self, forKey: .ts)) ?? 0
        trainSession = try? c.decodeIfPresent(String.self, forKey: .trainSession)
        // 未知 lane 视为待定：拿不准的东西绝不当作可转发。
        lane = Lane(rawValue: (try? c.decode(String.self, forKey: .lane)) ?? "") ?? .deferred
        state = CardState(rawValue: (try? c.decode(String.self, forKey: .state)) ?? "") ?? .pending
        importance = (try? c.decode(Int.self, forKey: .importance)) ?? 0
        suggestedLane = Lane(rawValue: (try? c.decode(String.self, forKey: .suggestedLane)) ?? "")
        suggestedImportance = (try? c.decode(Int.self, forKey: .suggestedImportance)) ?? 0
        category = try? c.decodeIfPresent(String.self, forKey: .category)
        reason = try? c.decodeIfPresent(String.self, forKey: .reason)
        uncertain = (try? c.decode(Bool.self, forKey: .uncertain)) ?? false
        confidence = (try? c.decode(Double.self, forKey: .confidence)) ?? 0
        verdictBy = try? c.decodeIfPresent(String.self, forKey: .verdictBy)
        note = try? c.decodeIfPresent(String.self, forKey: .note)
        labelBy = try? c.decodeIfPresent(String.self, forKey: .labelBy)
        activityKind = ActivityKind(rawValue: (try? c.decode(String.self, forKey: .activityKind)) ?? "")
        effort = Effort(rawValue: (try? c.decode(String.self, forKey: .effort)) ?? "")
        fragment = (try? c.decode(Bool.self, forKey: .fragment)) ?? false
        verifyStatus = try? c.decodeIfPresent(String.self, forKey: .verifyStatus)
        verifyNote = try? c.decodeIfPresent(String.self, forKey: .verifyNote)
    }
}

// MARK: - /api/v1/groups

public struct GroupsResponse: Decodable, Sendable {
    public let groups: [Group]

    enum CodingKeys: String, CodingKey { case groups }

    public struct Group: Decodable, Sendable, Identifiable {
        public var id: String { groupID }
        public let groupID: String
        public let name: String?

        enum CodingKeys: String, CodingKey {
            case groupID = "id"
            case name
        }
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        groups = (try? c.decode([Group].self, forKey: .groups)) ?? []
    }
}

// MARK: - /api/v1/digest/preview

/// 日报预览只暴露服务端实际接受的范围，避免请求被静默回落。
public enum DigestPreviewScope: Int, CaseIterable, Identifiable, Sendable {
    case day = 24
    case week = 168

    public var id: Int { rawValue }

    public var title: String {
        switch self {
        case .day: return "24 小时"
        case .week: return "7 天"
        }
    }
}

public struct DigestPreview: Decodable, Sendable {
    public let hours: Int
    public let text: String

    enum CodingKeys: String, CodingKey { case hours, text }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        hours = (try? c.decode(Int.self, forKey: .hours)) ?? 0
        text = (try? c.decode(String.self, forKey: .text)) ?? ""
    }
}

// MARK: - /api/v1/config

public struct ConfigSnapshot: Decodable, Sendable {
    public let allowGroups: [String]
    public let sinkGroup: String
    public let dryRun: Bool
    public let maxPerHour: Int
    public let dailyCap: Int
    public let sourceHost: String
    public let sourcePort: Int
    public let sourceHasAccessToken: Bool
    public let llm: LLMView
    public let train: TrainConfig
    public let webUIHost: String
    public let webUIPort: Int
    public let webUIAllowRemote: Bool
    public let overridesPath: String

    public struct TrainConfig: Decodable, Sendable {
        public let targetCount: Int
        public let targetHours: Int
        public let maxCount: Int
        public let minConfirmed: Int

        enum CodingKeys: String, CodingKey {
            case targetCount = "target_count"
            case targetHours = "target_hours"
            case maxCount = "max_count"
            case minConfirmed = "min_confirmed"
        }

        public init(from decoder: Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            targetCount = (try? c.decode(Int.self, forKey: .targetCount)) ?? 0
            targetHours = (try? c.decode(Int.self, forKey: .targetHours)) ?? 0
            maxCount = (try? c.decode(Int.self, forKey: .maxCount)) ?? 0
            minConfirmed = (try? c.decode(Int.self, forKey: .minConfirmed)) ?? 0
        }

        init(targetCount: Int, targetHours: Int, maxCount: Int, minConfirmed: Int) {
            self.targetCount = targetCount
            self.targetHours = targetHours
            self.maxCount = maxCount
            self.minConfirmed = minConfirmed
        }
    }

    static let emptyTrain = TrainConfig(targetCount: 0, targetHours: 0, maxCount: 0, minConfirmed: 0)

    public struct LLMView: Decodable, Sendable {
        public let provider: String
        public let baseURL: String
        public let model: String
        public let hasKey: Bool

        enum CodingKeys: String, CodingKey {
            case provider
            case baseURL = "base_url"
            case model
            case hasKey = "has_key"
        }

        public init(from decoder: Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            provider = (try? c.decode(String.self, forKey: .provider)) ?? "off"
            baseURL = (try? c.decode(String.self, forKey: .baseURL)) ?? ""
            model = (try? c.decode(String.self, forKey: .model)) ?? ""
            hasKey = (try? c.decode(Bool.self, forKey: .hasKey)) ?? false
        }

        init(provider: String, baseURL: String, model: String, hasKey: Bool) {
            self.provider = provider
            self.baseURL = baseURL
            self.model = model
            self.hasKey = hasKey
        }
    }

    enum CodingKeys: String, CodingKey {
        case allowGroups = "allow_groups"
        case sinkGroup = "sink_group"
        case dryRun = "dry_run"
        case maxPerHour = "max_per_hour"
        case dailyCap = "daily_cap"
        case sourceHost = "source_host"
        case sourcePort = "source_port"
        case sourceHasAccessToken = "source_has_access_token"
        case llm
        case train
        case webUIHost = "webui_host"
        case webUIPort = "webui_port"
        case webUIAllowRemote = "webui_allow_remote"
        case overridesPath = "overrides_path"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        allowGroups = (try? c.decode([String].self, forKey: .allowGroups)) ?? []
        sinkGroup = (try? c.decode(String.self, forKey: .sinkGroup)) ?? ""
        dryRun = (try? c.decode(Bool.self, forKey: .dryRun)) ?? true
        maxPerHour = (try? c.decode(Int.self, forKey: .maxPerHour)) ?? 0
        dailyCap = (try? c.decode(Int.self, forKey: .dailyCap)) ?? 0
        sourceHost = (try? c.decode(String.self, forKey: .sourceHost)) ?? ""
        sourcePort = (try? c.decode(Int.self, forKey: .sourcePort)) ?? 0
        sourceHasAccessToken = (try? c.decode(Bool.self, forKey: .sourceHasAccessToken)) ?? false
        llm = (try? c.decode(LLMView.self, forKey: .llm)) ?? LLMView.empty
        train = (try? c.decode(TrainConfig.self, forKey: .train)) ?? ConfigSnapshot.emptyTrain
        webUIHost = (try? c.decode(String.self, forKey: .webUIHost)) ?? "127.0.0.1"
        webUIPort = (try? c.decode(Int.self, forKey: .webUIPort)) ?? 0
        webUIAllowRemote = (try? c.decode(Bool.self, forKey: .webUIAllowRemote)) ?? false
        overridesPath = (try? c.decode(String.self, forKey: .overridesPath)) ?? ""
    }
}

extension ConfigSnapshot.LLMView {
    static let empty = ConfigSnapshot.LLMView(provider: "off", baseURL: "", model: "", hasKey: false)
}

// MARK: - 错误响应

public struct ServerError: Decodable, Sendable, Error, LocalizedError {
    public let error: String
    public let code: ServerErrorCode?

    public var errorDescription: String? { error }
}

// MARK: - 写操作回执（第 3 步）

/// POST /api/v1/reviews → {"ok":true,"seq":N,"lane":"…"}
public struct ReviewAck: Decodable, Sendable {
    public let ok: Bool
    public let seq: Int64
    public let lane: String

    enum CodingKeys: String, CodingKey { case ok, seq, lane }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        ok = (try? c.decode(Bool.self, forKey: .ok)) ?? true
        seq = (try? c.decode(Int64.self, forKey: .seq)) ?? 0
        lane = (try? c.decode(String.self, forKey: .lane)) ?? ""
    }
}

/// 批量 / 一键同意 → {"updated":N,"skipped":M}
public struct BulkAck: Decodable, Sendable {
    public let updated: Int
    public let skipped: Int

    enum CodingKeys: String, CodingKey { case updated, skipped }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        updated = (try? c.decode(Int.self, forKey: .updated)) ?? 0
        skipped = (try? c.decode(Int.self, forKey: .skipped)) ?? 0
    }
}

/// PUT/DELETE /api/v1/profile → {"profile": "…"}（清空后是 config.yaml 里的基础描述）
public struct ProfileResp: Decodable, Sendable {
    public let profile: String

    enum CodingKeys: String, CodingKey { case profile }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        profile = (try? c.decode(String.self, forKey: .profile)) ?? ""
    }
}

/// POST /api/v1/config → {"saved":true,"restart_required":true,"notice":"…","config":{…}}
public struct ConfigSaveAck: Decodable, Sendable {
    public let saved: Bool
    public let restartRequired: Bool
    public let notice: String
    public let config: ConfigSnapshot?

    enum CodingKeys: String, CodingKey {
        case saved
        case restartRequired = "restart_required"
        case notice
        case config
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        saved = (try? c.decode(Bool.self, forKey: .saved)) ?? true
        restartRequired = (try? c.decode(Bool.self, forKey: .restartRequired)) ?? false
        notice = (try? c.decode(String.self, forKey: .notice)) ?? ""
        config = try? c.decodeIfPresent(ConfigSnapshot.self, forKey: .config)
    }
}

/// POST /api/v1/config 的请求体。字段与 internal/webui 的 configPostReq 对齐。
/// 只发要改的字段（可空=不改），确认位原样透传给服务端裁决。
public struct ConfigPutRequest: Encodable, Sendable {
    public var allowGroups: [String]?
    public var sinkGroup: String?
    public var dryRun: Bool?
    public var confirmSinkChange: Bool?
    public var confirmDisableDryRun: Bool?
    public var maxPerHour: Int?
    public var dailyCap: Int?
    public var trainTargetCount: Int?
    public var trainTargetHours: Int?
    public var trainMinConfirmed: Int?
    public var trainMaxCount: Int?
    public var sourceAccessToken: String?
    public var llmProvider: String?
    public var llmBaseURL: String?
    public var llmAPIKey: String?
    public var llmModel: String?

    public enum CodingKeys: String, CodingKey {
        case allowGroups = "allow_groups"
        case sinkGroup = "sink_group"
        case dryRun = "dry_run"
        case confirmSinkChange = "confirm_sink_change"
        case confirmDisableDryRun = "confirm_disable_dry_run"
        case maxPerHour = "max_per_hour"
        case dailyCap = "daily_cap"
        case trainTargetCount = "train_target_count"
        case trainTargetHours = "train_target_hours"
        case trainMinConfirmed = "train_min_confirmed"
        case trainMaxCount = "train_max_count"
        case sourceAccessToken = "source_access_token"
        case llmProvider = "llm_provider"
        case llmBaseURL = "llm_base_url"
        case llmAPIKey = "llm_api_key"
        case llmModel = "llm_model"
    }

    public init() {}
}

/// 服务端配置类错误（400）：{"error": "…", "code": "confirm_sink_change"}。
public struct ServerConfigError: Decodable, Sendable, Error {
    public let error: String
    public let code: ServerErrorCode?
}

// MARK: - 任意 JSON（用于 status.app 这类形状不固定的字段）

public enum JSONValue: Decodable, Sendable, Equatable {
    case null
    case bool(Bool)
    case number(Double)
    case string(String)
    case array([JSONValue])
    case object([String: JSONValue])

    public init(from decoder: Decoder) throws {
        let c = try decoder.singleValueContainer()
        if c.decodeNil() { self = .null; return }
        if let b = try? c.decode(Bool.self) { self = .bool(b); return }
        if let n = try? c.decode(Double.self) { self = .number(n); return }
        if let s = try? c.decode(String.self) { self = .string(s); return }
        if let a = try? c.decode([JSONValue].self) { self = .array(a); return }
        if let o = try? c.decode([String: JSONValue].self) { self = .object(o); return }
        throw DecodingError.dataCorruptedError(in: c, debugDescription: "未知的 JSON 值")
    }
}
