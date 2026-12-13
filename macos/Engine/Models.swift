import Foundation

// 服务端 DTO 的 Swift 镜像。
// 纪律：服务端字段只加不改；这里所有字段都必须可选或有默认值，
// 未知字段一律忽略（Codable 默认行为），缺失字段不得解码失败。

// MARK: - /api/v1/status

public struct StatusResponse: Decodable, Sendable {
    public let version: String
    public let uptimeSeconds: Int64
    public let sourceConnected: Bool
    public let dropped: Int64
    public let dryRun: Bool
    public let sinkGroup: String
    public let groups: [String]
    public let counts: Counts
    public let pending: Int
    public let llmProvider: String
    public let llmModel: String?
    public let webUIHost: String
    public let webUIPort: Int
    public let train: TrainView
    public let app: JSONValue?

    public struct Counts: Decodable, Sendable {
        public let total: Int
        public let immediate: Int
        public let digest: Int
        public let ignored: Int
    }

    public struct TrainView: Decodable, Sendable {
        public let collected: Int
    }

    enum CodingKeys: String, CodingKey {
        case version
        case uptimeSeconds = "uptime_seconds"
        case sourceConnected = "source_connected"
        case dropped, dryRun = "dry_run"
        case sinkGroup = "sink_group"
        case groups, counts, pending
        case llmProvider = "llm_provider"
        case llmModel = "llm_model"
        case webUIHost = "webui_host"
        case webUIPort = "webui_port"
        case train, app
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        version = (try? c.decode(String.self, forKey: .version)) ?? ""
        uptimeSeconds = (try? c.decode(Int64.self, forKey: .uptimeSeconds)) ?? 0
        sourceConnected = (try? c.decode(Bool.self, forKey: .sourceConnected)) ?? false
        dropped = (try? c.decode(Int64.self, forKey: .dropped)) ?? 0
        dryRun = (try? c.decode(Bool.self, forKey: .dryRun)) ?? true
        sinkGroup = (try? c.decode(String.self, forKey: .sinkGroup)) ?? ""
        groups = (try? c.decode([String].self, forKey: .groups)) ?? []
        counts = (try? c.decode(Counts.self, forKey: .counts)) ?? Counts.empty
        pending = (try? c.decode(Int.self, forKey: .pending)) ?? 0
        llmProvider = (try? c.decode(String.self, forKey: .llmProvider)) ?? "off"
        llmModel = try? c.decodeIfPresent(String.self, forKey: .llmModel)
        webUIHost = (try? c.decode(String.self, forKey: .webUIHost)) ?? "127.0.0.1"
        webUIPort = (try? c.decode(Int.self, forKey: .webUIPort)) ?? 0
        train = (try? c.decode(TrainView.self, forKey: .train)) ?? TrainView(collected: 0)
        app = try? c.decodeIfPresent(JSONValue.self, forKey: .app)
    }

    // 供测试构造空值。
    private init() {
        version = ""; uptimeSeconds = 0; sourceConnected = false; dropped = 0
        dryRun = true; sinkGroup = ""; groups = []; counts = .empty; pending = 0
        llmProvider = "off"; llmModel = nil; webUIHost = "127.0.0.1"
        webUIPort = 0; train = TrainView(collected: 0); app = nil
    }

    public static let empty = StatusResponse()
}

extension StatusResponse.Counts {
    static let empty = StatusResponse.Counts(total: 0, immediate: 0, digest: 0, ignored: 0)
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
    public let llm: LLMView
    public let webUIHost: String
    public let webUIPort: Int
    public let webUIAllowRemote: Bool

    public struct LLMView: Decodable, Sendable {
        public let provider: String
        public let baseURL: String
        public let model: String
        public let hasKey: Bool
    }

    enum CodingKeys: String, CodingKey {
        case allowGroups = "allow_groups"
        case sinkGroup = "sink_group"
        case dryRun = "dry_run"
        case maxPerHour = "max_per_hour"
        case dailyCap = "daily_cap"
        case llm
        case webUIHost = "webui_host"
        case webUIPort = "webui_port"
        case webUIAllowRemote = "webui_allow_remote"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        allowGroups = (try? c.decode([String].self, forKey: .allowGroups)) ?? []
        sinkGroup = (try? c.decode(String.self, forKey: .sinkGroup)) ?? ""
        dryRun = (try? c.decode(Bool.self, forKey: .dryRun)) ?? true
        maxPerHour = (try? c.decode(Int.self, forKey: .maxPerHour)) ?? 0
        dailyCap = (try? c.decode(Int.self, forKey: .dailyCap)) ?? 0
        llm = (try? c.decode(LLMView.self, forKey: .llm)) ?? LLMView.empty
        webUIHost = (try? c.decode(String.self, forKey: .webUIHost)) ?? "127.0.0.1"
        webUIPort = (try? c.decode(Int.self, forKey: .webUIPort)) ?? 0
        webUIAllowRemote = (try? c.decode(Bool.self, forKey: .webUIAllowRemote)) ?? false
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
