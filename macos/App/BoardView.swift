import SwiftUI
import QunshaoEngine

/// 第 2 步：只读看板。四泳道 + 状态栏，文案与卡片排序沿用 Web 面板。
/// 只渲染服务端返回的卡片，不本地重排、不聚合、不裁决。
struct BoardView: View {
    @ObservedObject var model: EngineViewModel
    @State private var board = BoardModel()
    @State private var stats: ReviewStats?
    @State private var digest: DigestPreview?
    @State private var groups: [GroupsResponse.Group] = []
    @State private var scopeHours = 24
    @State private var lastError: String?
    @State private var loading = false
    @State private var laneFilter: Lane?

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            header
            Divider()
            if board.cards.isEmpty && !loading {
                emptyState
            } else {
                lanes
            }
            Divider()
            footer
        }
        .task(id: scopeHours) { await load() }
        .onReceive(NotificationCenter.default.publisher(for: .qunshaoDataChanged)) { _ in
            Task { await load() }
        }
    }

    private var header: some View {
        HStack(spacing: 12) {
            Text("看板")
                .font(.headline)
            Text("AI 先把每条消息按理解放进泳道；分得不对的卡片请在网页面板里处理。")
                .font(.footnote)
                .foregroundStyle(.secondary)
            Spacer()
            scopePicker
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 10)
    }

    private var scopePicker: some View {
        Picker("范围", selection: $scopeHours) {
            Text("24 小时").tag(24)
            Text("7 天").tag(24 * 7)
            Text("30 天").tag(24 * 30)
        }
        .pickerStyle(.segmented)
        .labelsHidden()
        .fixedSize()
    }

    private var lanes: some View {
        HStack(alignment: .top, spacing: 12) {
            ForEach(BoardModel.laneOrder, id: \.self) { lane in
                LaneColumn(lane: lane, cards: board.cards(in: lane), total: board.count(in: lane))
            }
        }
        .padding(16)
    }

    private var emptyState: some View {
        VStack(spacing: 6) {
            Text("这个范围里没有卡片")
                .font(.headline)
            Text("消息进来后，AI 会把它们分到这里。")
                .font(.footnote)
                .foregroundStyle(.secondary)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    private var footer: some View {
        HStack(spacing: 16) {
            if let stats {
                Text("范围内 \(stats.total) 条 · 已裁决 \(stats.reviewed)")
                Button("效果检查") { Task { await loadStats() } }
                    .disabled(loading)
            }
            Spacer()
            if let digest {
                Text("日报（\(digest.hours) 小时）预览")
            }
        }
        .font(.caption)
        .foregroundStyle(.secondary)
        .padding(.horizontal, 16)
        .padding(.vertical, 8)
    }

    private func load() async {
        loading = true
        defer { loading = false }
        do {
            let cards = try await model.getCards(hours: scopeHours)
            board = BoardModel.make(cards)
            await loadStats()
            digest = try? await model.getDigestPreview(hours: scopeHours)
            groups = (try? await model.getGroups())?.groups ?? []
        } catch {
            lastError = error.localizedDescription
        }
    }

    private func loadStats() async {
        stats = try? await model.getReviewStats(scopeHours: scopeHours)
    }
}

private extension Notification.Name {
    static let qunshaoDataChanged = Notification.Name("QunshaoDataChanged")
}

// MARK: - 单列泳道

private struct LaneColumn: View {
    let lane: Lane
    let cards: [Card]
    let total: Int

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .firstTextBaseline) {
                Text(LaneText.name(lane))
                    .font(.headline)
                Text("\(total)")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(.secondary)
                Spacer()
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 6)
            .background(Color(nsColor: .separatorColor).opacity(0.35))
            .clipShape(RoundedRectangle(cornerRadius: 6))

            ScrollView {
                LazyVStack(alignment: .leading, spacing: 8) {
                    if cards.isEmpty {
                        Text("—")
                            .font(.caption)
                            .foregroundStyle(.tertiary)
                            .frame(maxWidth: .infinity)
                    } else {
                        ForEach(cards) { card in
                            CardRow(card: card)
                        }
                    }
                }
                .padding(2)
            }
        }
    }
}

private struct CardRow: View {
    let card: Card

    var body: some View {
        VStack(alignment: .leading, spacing: 3) {
            HStack(spacing: 6) {
                Text("\(card.seq)")
                    .font(.caption2.weight(.semibold))
                    .foregroundStyle(.secondary)
                if card.atMe {
                    Text("你有被 @")
                        .font(.caption2)
                        .padding(.horizontal, 6)
                        .padding(.vertical, 1)
                        .background(Color.blue.opacity(0.15))
                        .clipShape(Capsule())
                }
                Spacer()
            }
            Text(card.text)
                .font(.callout)
                .fixedSize(horizontal: false, vertical: true)
                .textSelection(.enabled)
                .lineLimit(4)
            if let name = card.senderName, !name.isEmpty {
                Text("来源：\(name)")
                    .font(.caption2)
                    .foregroundStyle(.secondary)
            }
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color(nsColor: .controlBackgroundColor).opacity(0.6))
        .clipShape(RoundedRectangle(cornerRadius: 6))
    }
}
