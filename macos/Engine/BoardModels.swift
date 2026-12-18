import Foundation

// 第 2 步：只读看板所需的服务端 DTO 镜像。
// 全部字段可选/带默认值，未知字段忽略；不改写任何服务端语义。

// MARK: - /api/v1/reviews/stats（效果检查）

public struct ReviewStats: Decodable, Sendable {
    public let scopeHours: Int
    public let total: Int
    public let reviewed: Int
    public let unreviewed: Int
    public let adjusted: Int
    public let comparable: Int
    public let agree: Int
    public let agreeRate: Double
    public let uncertainPending: Int
    public let laneCounts: [String: Int]
    public let suggestedCounts: [String: Int]
    public let matrix: [String: [String: Int]]
    public let missed: [StatsSample]
    public let missedCount: Int
    public let falsePositive: [StatsSample]
    public let falsePositiveCount: Int
    public let learnable: Int
    public let minConfirmed: Int

    enum CodingKeys: String, CodingKey {
        case scopeHours = "scope_hours"
        case total, reviewed, unreviewed, adjusted, comparable, agree
        case agreeRate = "agree_rate"
        case uncertainPending = "uncertain_pending"
        case laneCounts = "lane_counts"
        case suggestedCounts = "suggested_counts"
        case matrix, missed
        case missedCount = "missed_count"
        case falsePositive = "false_positive"
        case falsePositiveCount = "false_positive_count"
        case learnable
        case minConfirmed = "min_confirmed"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        scopeHours = (try? c.decode(Int.self, forKey: .scopeHours)) ?? 24
        total = (try? c.decode(Int.self, forKey: .total)) ?? 0
        reviewed = (try? c.decode(Int.self, forKey: .reviewed)) ?? 0
        unreviewed = (try? c.decode(Int.self, forKey: .unreviewed)) ?? 0
        adjusted = (try? c.decode(Int.self, forKey: .adjusted)) ?? 0
        comparable = (try? c.decode(Int.self, forKey: .comparable)) ?? 0
        agree = (try? c.decode(Int.self, forKey: .agree)) ?? 0
        // agree_rate 在 Go 侧可能是 float64 或 0 值；缺字段视为 0
        agreeRate = (try? c.decode(Double.self, forKey: .agreeRate)) ?? 0
        uncertainPending = (try? c.decode(Int.self, forKey: .uncertainPending)) ?? 0
        laneCounts = (try? c.decode([String: Int].self, forKey: .laneCounts)) ?? [:]
        suggestedCounts = (try? c.decode([String: Int].self, forKey: .suggestedCounts)) ?? [:]
        matrix = (try? c.decode([String: [String: Int]].self, forKey: .matrix)) ?? [:]
        missed = (try? c.decode([StatsSample].self, forKey: .missed)) ?? []
        missedCount = (try? c.decode(Int.self, forKey: .missedCount)) ?? 0
        falsePositive = (try? c.decode([StatsSample].self, forKey: .falsePositive)) ?? []
        falsePositiveCount = (try? c.decode(Int.self, forKey: .falsePositiveCount)) ?? 0
        learnable = (try? c.decode(Int.self, forKey: .learnable)) ?? 0
        minConfirmed = (try? c.decode(Int.self, forKey: .minConfirmed)) ?? 0
    }

    public func laneCount(_ lane: Lane) -> Int { laneCounts[lane.rawValue] ?? 0 }
    public func suggestedCount(_ lane: Lane) -> Int { suggestedCounts[lane.rawValue] ?? 0 }
}

public struct StatsSample: Decodable, Sendable, Identifiable {
    public var id: Int64 { seq }
    public let seq: Int64
    public let text: String?
    public let category: String?
    public let reason: String?

    enum CodingKeys: String, CodingKey {
        case seq, text, category, reason
    }
}

// MARK: - 看板分组（服务端卡片 + 泳道，UI 自己不重排）

public struct BoardModel: Sendable {
    public var cards: [Card] = []

    public init() {}

    public init(cards: [Card]) {
        self.cards = cards
    }

    /// 泳道顺序与 Web 面板一致：立刻转发 / 日报 / 待定 / 忽略。
    public static let laneOrder: [Lane] = [.forward, .digest, .deferred, .ignore]

    public func cards(in lane: Lane) -> [Card] {
        // Web 面板同批内按 seq 逆序（新的在前）。
        cards.filter { $0.lane == lane }.sorted { $0.seq > $1.seq }
    }

    public func count(in lane: Lane) -> Int { cards(in: lane).count }

    public static func make(_ response: CardsResponse) -> BoardModel {
        BoardModel(cards: response.cards)
    }
}

/// 看板顶部的五类筛选。`all` 用于保留完整泳道视图，其余四项与原独立页面一一对应。
public enum BoardFilter: String, CaseIterable, Identifiable, Sendable {
    case all
    case forward
    case digest
    case deferred
    case ignore

    public var id: String { rawValue }

    public var title: String {
        switch self {
        case .all: return "全部"
        case .forward: return "立刻转发"
        case .digest: return "进日报"
        case .deferred: return "待定"
        case .ignore: return "忽略"
        }
    }

    public var includedLanes: [Lane] {
        switch self {
        case .all: return BoardModel.laneOrder
        case .forward: return [.forward]
        case .digest: return [.digest]
        case .deferred: return [.deferred]
        case .ignore: return [.ignore]
        }
    }

    public func includes(_ lane: Lane) -> Bool {
        includedLanes.contains(lane)
    }
}

extension BoardModel {
    public func filtered(by filter: BoardFilter) -> BoardModel {
        BoardModel(cards: cards.filter { filter.includes($0.lane) })
    }
}
