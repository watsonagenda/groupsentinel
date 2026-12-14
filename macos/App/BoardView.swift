import SwiftUI
import QunshaoEngine

/// 看板：第 2 步（只读）+ 第 3 步（写操作）。
/// 纪律：只渲染服务端返回的卡片，不本地重排/聚合；二次确认由服务端裁决。
struct BoardView: View {
    @ObservedObject var model: EngineViewModel
    @State private var board = BoardModel()
    @State private var stats: ReviewStats?
    @State private var digest: DigestPreview?
    @State private var groups: [GroupsResponse.Group] = []
    @State private var scopeHours = 24
    @State private var searchText = ""
    @State private var lastError: String?
    @State private var loading = false

    // 写操作
    @State private var selection: Set<Int64> = []
    @State private var actionError: String?
    @State private var confirmRequest: ConfirmRequest?
    @State private var pendingRetry: (() async throws -> Void)?

    /// 服务端要求二次确认时，由服务端的 code 触发。
    private struct ConfirmRequest: Identifiable {
        let id = UUID()
        let message: String
        let action: WriteAction
    }

    /// 确认后原样重试同一个写操作（确认位已在请求体中带上）。
    private enum WriteAction: Identifiable {
        case review(seq: Int64, lane: Lane)
        case bulk(lane: Lane)
        case confirmAuto
        case profileClear

        var id: String {
            switch self {
            case .review(let seq, let lane): return "review-\(seq)-\(lane.rawValue)"
            case .bulk(let lane): return "bulk-\(lane.rawValue)"
            case .confirmAuto: return "confirm-auto"
            case .profileClear: return "profile-clear"
            }
        }
    }

    private var selectedSeqs: [Int64] { Array(selection).sorted() }
    private var visibleBoard: BoardModel {
        let query = searchText.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !query.isEmpty else { return board }
        return BoardModel(cards: board.cards.filter { card in
            [card.text, card.senderName, card.groupName, card.category, card.reason]
                .compactMap { $0 }
                .contains { $0.localizedCaseInsensitiveContains(query) }
        })
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            header
            Divider()
            let failure = LoadFailurePresentation(hasData: !board.cards.isEmpty, message: lastError)
            if let message = failure.inlineMessage {
                RefreshErrorBanner(message: message) { Task { await load() } }
                Divider()
            }
            if visibleBoard.cards.isEmpty && !loading {
                if let message = failure.blockingMessage {
                    errorState(message)
                } else {
                    emptyState
                }
            } else {
                lanes
            }
            if let actionError {
                HStack(spacing: 8) {
                    Image(systemName: "exclamationmark.triangle.fill")
                        .foregroundStyle(.orange)
                    Text(actionError)
                        .font(.caption)
                        .fixedSize(horizontal: false, vertical: true)
                    Spacer()
                    Button("知道了") { self.actionError = nil }
                        .controlSize(.small)
                }
                .padding(.horizontal, 16)
                .padding(.vertical, 6)
                .background(Color.orange.opacity(0.12))
            }
            Divider()
            footer
        }
        .task(id: scopeHours) { await load() }
        .onReceive(NotificationCenter.default.publisher(for: .qunshaoEngineReady)) { _ in
            // 引擎就绪前 client 还是 nil，请求发不出去；就绪后重新拉一次。
            Task { await load() }
        }
        .onReceive(NotificationCenter.default.publisher(for: .qunshaoDataChanged)) { _ in
            Task { await load() }
        }
        .searchable(text: $searchText, placement: .toolbar, prompt: "搜索消息")
        .onChange(of: searchText) { _, _ in
            selection.removeAll()
        }
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                Button {
                    Task { await load() }
                } label: {
                    Image(systemName: "arrow.clockwise")
                }
                .help("刷新看板")
                .accessibilityLabel("刷新看板")
                .disabled(loading)
            }
        }
        .alert(item: $confirmRequest) { req in
            Alert(
                title: Text("这个操作会改变群哨的行为"),
                message: Text(req.message),
                primaryButton: .cancel { confirmRequest = nil },
                secondaryButton: .destructive(Text("确认")) { Task { await runConfirmed() } }
            )
        }
    }

    // MARK: - 顶部

    private var header: some View {
        HStack(spacing: 12) {
            Text("看板")
                .font(.headline)
            Text("AI 先把每条消息按理解放进泳道。")
                .font(.footnote)
                .foregroundStyle(.secondary)
            Spacer()
            if !selection.isEmpty {
                Text("已选 \(selection.count) 条")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
            Menu("批量改判") {
                ForEach(BoardModel.laneOrder, id: \.self) { lane in
                    Button(LaneText.name(lane)) { Task { await bulkReview(to: lane) } }
                }
            }
            .disabled(selection.isEmpty || loading)
            Button("一键同意") { Task { await confirmAuto() } }
                .disabled(selection.isEmpty || loading)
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
        ScrollView(.horizontal) {
            HStack(alignment: .top, spacing: 12) {
                ForEach(BoardModel.laneOrder, id: \.self) { lane in
                    LaneColumn(lane: lane,
                               cards: visibleBoard.cards(in: lane),
                               total: visibleBoard.count(in: lane),
                               selection: $selection,
                               onReview: { card, newLane in Task { await review(card.seq, to: newLane) } })
                    .frame(width: 240)
                }
            }
            .padding(16)
        }
    }

    private var emptyState: some View {
        VStack(spacing: 6) {
            Text(searchText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                 ? "这个范围里没有卡片"
                 : "没有匹配的消息")
                .font(.headline)
            Text(searchText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                 ? "消息进来后，AI 会把它们分到这里。"
                 : "换个关键词试试。")
                .font(.footnote)
                .foregroundStyle(.secondary)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    /// 取数失败必须显式报错：404 之类的失败不能伪装成「没有卡片」。
    /// 服务端错误原文照搬，不自行解释。
    private func errorState(_ message: String) -> some View {
        VStack(spacing: 8) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(.title3)
                .foregroundStyle(.orange)
            Text("看板没能取到数据")
                .font(.headline)
            Text(message)
                .font(.footnote)
                .foregroundStyle(.secondary)
                .multilineTextAlignment(.center)
                .frame(maxWidth: 420)
            Button("重试") { Task { await load() } }
                .controlSize(.small)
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

    // MARK: - 数据

    private func load() async {
        loading = true
        defer { loading = false }
        do {
            let cards = try await model.getCards(hours: scopeHours)
            board = BoardModel.make(cards)
            selection.removeAll()
            lastError = nil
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

    // MARK: - 写操作

    private func review(_ seq: Int64, to lane: Lane) async {
        do {
            _ = try await model.postReview(seq: seq, lane: lane)
            actionError = nil
            selection.removeAll()
            await load()
        } catch let e as EngineClientError {
            handleWriteError(e, action: .review(seq: seq, lane: lane), retry: {
                _ = try await self.model.postReview(seq: seq, lane: lane)
            })
        } catch {
            actionError = error.localizedDescription
        }
    }

    private func bulkReview(to lane: Lane) async {
        guard !selectedSeqs.isEmpty else { return }
        let seqs = selectedSeqs
        do {
            let ack = try await model.postReviews(seqs: seqs, lane: lane)
            actionError = ack.skipped > 0 ? "\(ack.skipped) 条不在当前窗口，已跳过" : nil
            selection.removeAll()
            await load()
        } catch let e as EngineClientError {
            handleWriteError(e, action: .bulk(lane: lane), retry: {
                _ = try await self.model.postReviews(seqs: seqs, lane: lane)
            })
        } catch {
            actionError = error.localizedDescription
        }
    }

    /// 一键同意：由服务端决定哪些能同意（它自己跳过拿不准的）。
    private func confirmAuto() async {
        guard !selectedSeqs.isEmpty else { return }
        let seqs = selectedSeqs
        do {
            let ack = try await model.postConfirmAuto(seqs: seqs)
            actionError = ack.skipped > 0 ? "\(ack.skipped) 条没有可同意的模型建议，已跳过" : nil
            selection.removeAll()
            await load()
        } catch let e as EngineClientError {
            handleWriteError(e, action: .confirmAuto, retry: {
                _ = try await self.model.postConfirmAuto(seqs: seqs)
            })
        } catch {
            actionError = error.localizedDescription
        }
    }

    /// 需要二次确认 → 记下动作；其它错误 → 原文显示，不静默吞。
    private func handleWriteError(_ e: EngineClientError, action: WriteAction,
                                 retry: @escaping () async throws -> Void) {
        if case .needsConfirmation(_, let message) = e {
            confirmRequest = ConfirmRequest(message: message, action: action)
            pendingRetry = retry
            return
        }
        actionError = e.localizedDescription
    }

    /// 点击确认后原样重试（确认位已在请求里带上）。
    private func runConfirmed() async {
        guard let retry = pendingRetry else { return }
        pendingRetry = nil
        confirmRequest = nil
        do {
            try await retry()
            actionError = nil
            await load()
        } catch let e as EngineClientError {
            actionError = e.localizedDescription
        } catch {
            actionError = error.localizedDescription
        }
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
    @Binding var selection: Set<Int64>
    let onReview: (Card, Lane) -> Void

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
                            CardRow(card: card, selected: selection.contains(card.seq)) {
                                if selection.contains(card.seq) {
                                    selection.remove(card.seq)
                                } else {
                                    selection.insert(card.seq)
                                }
                            } onReview: { newLane in
                                onReview(card, newLane)
                            }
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
    let selected: Bool
    let onToggle: () -> Void
    let onReview: (Lane) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 3) {
            HStack(spacing: 6) {
                Toggle("", isOn: Binding(get: { selected }, set: { _ in onToggle() }))
                    .toggleStyle(.checkbox)
                    .labelsHidden()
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
                Menu {
                    ForEach(BoardModel.laneOrder, id: \.self) { lane in
                        if lane != card.lane {
                            Button("改判为「\(LaneText.name(lane))」") { onReview(lane) }
                        }
                    }
                } label: {
                    Image(systemName: "arrow.left.arrow.right")
                }
                .menuStyle(.borderlessButton)
                .fixedSize()
                .help("把这条改判到别的泳道")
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
            judgementLine
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color(nsColor: .controlBackgroundColor).opacity(0.6))
        .clipShape(RoundedRectangle(cornerRadius: 6))
    }

    /// 判定依据（需求 §6 第 4 条）：importance / category / reason 必须可见。
    /// 没有判定信息时不渲染这一行，不占地方；模型拿不准时显式说明。
    @ViewBuilder
    private var judgementLine: some View {
        if card.hasVisibleJudgement {
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 6) {
                    Text("判定：\(LaneText.name(card.lane))")
                        .font(.caption2.weight(.medium))
                    if let category = card.category, !category.isEmpty {
                        Text(category)
                            .font(.caption2)
                            .padding(.horizontal, 5)
                            .padding(.vertical, 1)
                            .background(Color.secondary.opacity(0.12))
                            .clipShape(Capsule())
                    }
                    Spacer(minLength: 0)
                }
                if let reason = card.reason, !reason.isEmpty {
                    Text("理由：\(reason)")
                        .font(.caption2)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                        .textSelection(.enabled)
                }
                if card.uncertain {
                    // 红线第 5 条的界面体现：模型拿不准，交给人定。
                    Text("模型拿不准，请人工确认")
                        .font(.caption2.weight(.medium))
                        .foregroundStyle(.orange)
                }
            }
        }
    }
}
