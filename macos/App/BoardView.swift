import SwiftUI
import QunshaoEngine
import QunshaoDesign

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
    @State private var layout: BoardLayout = .grouped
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
                StatusNotice(
                    level: .warning,
                    message: actionError,
                    actionTitle: "知道了",
                    action: { self.actionError = nil }
                )
                .padding(.horizontal, Spacing.l)
                .padding(.vertical, Spacing.m)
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
        .navigationTitle("看板")
        .onChange(of: searchText) { _, _ in
            selection.removeAll()
        }
        .toolbar {
            ToolbarItemGroup(placement: .primaryAction) {
                Picker("布局", selection: $layout) {
                    ForEach(BoardLayout.allCases) { option in
                        Text(option.title).tag(option)
                    }
                }
                .pickerStyle(.segmented)
                .fixedSize()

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
        VStack(alignment: .leading, spacing: Spacing.s) {
            HStack(spacing: Spacing.m) {
                Text("AI 先把每条消息按理解放进泳道。")
                    .font(TypographyRole.caption.font)
                    .foregroundStyle(DesignColor.textSecondary)
                Spacer(minLength: Spacing.s)
                scopePicker
            }
            if !selection.isEmpty {
                HStack(spacing: Spacing.s) {
                    Text("已选 \(selection.count) 条")
                        .font(TypographyRole.caption.font)
                        .foregroundStyle(DesignColor.textSecondary)
                        .fixedSize()
                    Spacer(minLength: Spacing.s)
                    Menu("批量改判") {
                        ForEach(BoardModel.laneOrder, id: \.self) { lane in
                            Button(LaneText.name(lane)) { Task { await bulkReview(to: lane) } }
                        }
                    }
                    .fixedSize()
                    .disabled(loading)
                    Button("一键同意") { Task { await confirmAuto() } }
                        .fixedSize()
                        .disabled(loading)
                    Button("取消选择") { selection.removeAll() }
                        .fixedSize()
                        .buttonStyle(.borderless)
                }
            }
        }
        .padding(.horizontal, Spacing.l)
        .padding(.vertical, Spacing.s)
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

    @ViewBuilder
    private var lanes: some View {
        switch layout {
        case .grouped:
            GroupedBoardList(
                board: visibleBoard,
                selection: $selection,
                onReview: { card, newLane in Task { await review(card.seq, to: newLane) } }
            )
        case .horizontal:
            HorizontalBoardLanes(
                board: visibleBoard,
                selection: $selection,
                onReview: { card, newLane in Task { await review(card.seq, to: newLane) } }
            )
        }
    }

    private var emptyState: some View {
        UnavailableState(
            systemImage: searchText.isEmpty ? "tray" : "magnifyingglass",
            title: searchText.isEmpty ? "这个范围没有消息" : "没有匹配的消息",
            message: searchText.isEmpty ? "消息进来后，AI 会把它们分到这里。" : "换个关键词试试。",
            actionTitle: "刷新",
            action: { Task { await load() } }
        )
    }

    /// 取数失败必须显式报错：404 之类的失败不能伪装成「没有卡片」。
    /// 服务端错误原文照搬，不自行解释。
    private func errorState(_ message: String) -> some View {
        UnavailableState(
            systemImage: "wifi.exclamationmark",
            title: "看板没能取到数据",
            message: message,
            actionTitle: "重试",
            action: { Task { await load() } }
        )
    }

    private var footer: some View {
        HStack(spacing: Spacing.l) {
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
        .font(TypographyRole.caption.font)
        .foregroundStyle(DesignColor.textSecondary)
        .padding(.horizontal, Spacing.l)
        .padding(.vertical, Spacing.s)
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

// MARK: - 布局原型

enum BoardLayout: String, CaseIterable, Identifiable {
    case grouped
    case horizontal

    var id: String { rawValue }

    var title: String {
        switch self {
        case .grouped: return "分组"
        case .horizontal: return "横向"
        }
    }
}

private let laneWidth: CGFloat = 300
private let boardContentMaxWidth: CGFloat = 720
private let laneAccentWidth: CGFloat = 3

private struct GroupedBoardList: View {
    let board: BoardModel
    @Binding var selection: Set<Int64>
    let onReview: (Card, Lane) -> Void

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: Spacing.xxl) {
                ForEach(BoardModel.laneOrder, id: \.self) { lane in
                    VStack(alignment: .leading, spacing: Spacing.m) {
                        HStack(spacing: Spacing.s) {
                            Circle()
                                .fill(lane.boardColor)
                                .frame(width: Spacing.s, height: Spacing.s)
                                .accessibilityHidden(true)
                            Text(LaneText.name(lane))
                                .font(TypographyRole.heading.font)
                                .foregroundStyle(DesignColor.text)
                            Text("\(board.count(in: lane))")
                                .font(TypographyRole.caption.font.monospacedDigit())
                                .foregroundStyle(DesignColor.textSecondary)
                            Spacer()
                        }

                        let cards = board.cards(in: lane)
                        if cards.isEmpty {
                            Text("这个泳道暂时没有卡片")
                                .font(TypographyRole.caption.font)
                                .foregroundStyle(DesignColor.textTertiary)
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .padding(.vertical, Spacing.s)
                        } else {
                            LazyVStack(spacing: Spacing.m) {
                                ForEach(cards) { card in
                                    BoardCardRow(
                                        card: card,
                                        selected: selection.contains(card.seq),
                                        onToggle: toggle(card),
                                        onReview: { newLane in onReview(card, newLane) }
                                    )
                                    .transition(.move(edge: .top).combined(with: .opacity))
                                }
                            }
                            .animation(Motion.snappy, value: cards.map(\.id))
                        }
                    }
                }
            }
            .padding(Spacing.l)
            .frame(maxWidth: boardContentMaxWidth, alignment: .leading)
            .frame(maxWidth: .infinity)
        }
    }

    private func toggle(_ card: Card) -> () -> Void {
        {
            if selection.contains(card.seq) {
                selection.remove(card.seq)
            } else {
                selection.insert(card.seq)
            }
        }
    }
}

private struct HorizontalBoardLanes: View {
    let board: BoardModel
    @Binding var selection: Set<Int64>
    let onReview: (Card, Lane) -> Void

    var body: some View {
        // 双向 ScrollView 会把小于视口的内容居中；撑到视口尺寸后再顶左对齐，
        // 同时保留短内容的自然留白与长列表的横向、纵向滚动能力。
        GeometryReader { viewport in
            ScrollView([.horizontal, .vertical]) {
                HStack(alignment: .top, spacing: Spacing.l) {
                    ForEach(BoardModel.laneOrder, id: \.self) { lane in
                        VStack(alignment: .leading, spacing: Spacing.m) {
                            HStack(spacing: Spacing.s) {
                                Circle()
                                    .fill(lane.boardColor)
                                    .frame(width: Spacing.s, height: Spacing.s)
                                    .accessibilityHidden(true)
                                Text(LaneText.name(lane))
                                    .font(TypographyRole.heading.font)
                                Text("\(board.count(in: lane))")
                                    .font(TypographyRole.caption.font.monospacedDigit())
                                    .foregroundStyle(DesignColor.textSecondary)
                                Spacer()
                            }
                            .padding(.horizontal, Spacing.m)
                            .padding(.vertical, Spacing.s)
                            .background(
                                RoundedRectangle(cornerRadius: Radius.control)
                                    .fill(DesignColor.separator.opacity(0.35))
                            )

                            let cards = board.cards(in: lane)
                            if cards.isEmpty {
                                Text("—")
                                    .font(TypographyRole.caption.font)
                                    .foregroundStyle(DesignColor.textTertiary)
                                    .padding(.vertical, Spacing.s)
                            } else {
                                LazyVStack(spacing: Spacing.m) {
                                    ForEach(cards) { card in
                                        BoardCardRow(
                                            card: card,
                                            selected: selection.contains(card.seq),
                                            onToggle: toggle(card),
                                            onReview: { newLane in onReview(card, newLane) }
                                        )
                                        .transition(.move(edge: .top).combined(with: .opacity))
                                    }
                                }
                                .animation(Motion.snappy, value: cards.map(\.id))
                            }
                        }
                        .frame(width: laneWidth)
                    }
                }
                .padding(Spacing.l)
                .frame(
                    minWidth: viewport.size.width,
                    minHeight: viewport.size.height,
                    alignment: .topLeading
                )
            }
        }
    }

    private func toggle(_ card: Card) -> () -> Void {
        {
            if selection.contains(card.seq) {
                selection.remove(card.seq)
            } else {
                selection.insert(card.seq)
            }
        }
    }
}

struct BoardCardRow: View {
    let card: Card
    let selected: Bool
    let onToggle: () -> Void
    let onReview: (Lane) -> Void
    @State private var hovered = false
    @FocusState private var actionsFocused: Bool

    private var actionsVisible: Bool {
        hovered || selected || actionsFocused
    }

    var body: some View {
        DesignCard(isSelected: selected, isHovered: hovered) {
            VStack(alignment: .leading, spacing: Spacing.xs) {
                header
                Text(card.text)
                    .font(TypographyRole.body.font)
                    .foregroundStyle(DesignColor.text)
                    .fixedSize(horizontal: false, vertical: true)
                    .lineLimit(4)
                    .textSelection(.enabled)
                if let name = card.senderName, !name.isEmpty {
                    Text("来源：\(name)")
                        .font(TypographyRole.caption.font)
                        .foregroundStyle(DesignColor.textSecondary)
                }
                judgement
            }
        }
        .overlay(alignment: .leading) {
            RoundedRectangle(cornerRadius: Radius.control)
                .fill(card.lane.boardColor)
                .frame(width: laneAccentWidth)
                .padding(.vertical, Spacing.s)
        }
        .overlay(alignment: .trailing) {
            actions
                .padding(.trailing, Spacing.s)
                .padding(.top, Spacing.s)
                .opacity(actionsVisible ? 1 : 0.6)
                .animation(Motion.standard, value: actionsVisible)
        }
        .contentShape(Rectangle())
        .onHover { hovered = $0 }
        .onTapGesture(perform: onToggle)
        .animation(Motion.snappy, value: selected)
    }

    private var header: some View {
        HStack(spacing: Spacing.s) {
            Toggle("", isOn: Binding(get: { selected }, set: { _ in onToggle() }))
                .toggleStyle(.checkbox)
                .labelsHidden()
                .accessibilityLabel("选择消息 \(card.seq)")
            Text("\(card.seq)")
                .font(TypographyRole.caption.font.weight(.semibold).monospacedDigit())
                .foregroundStyle(DesignColor.textSecondary)
            if card.ts > 0 {
                Text(
                    Date(timeIntervalSince1970: TimeInterval(card.ts)),
                    format: .dateTime.month(.twoDigits).day(.twoDigits).hour().minute()
                )
                    .font(TypographyRole.caption.font.monospacedDigit())
                    .foregroundStyle(DesignColor.textTertiary)
                    .lineLimit(1)
            }
            if card.atMe {
                Text("你有被 @")
                    .font(TypographyRole.caption.font)
                    .foregroundStyle(NoticeLevel.info.color)
                    .fixedSize(horizontal: true, vertical: false)
            }

            Spacer(minLength: 0)
        }
    }

    @ViewBuilder
    private var judgement: some View {
        if card.hasVisibleJudgement {
            VStack(alignment: .leading, spacing: Spacing.xs) {
                HStack(spacing: Spacing.s) {
                    Text("判定：\(LaneText.name(card.lane))")
                        .font(TypographyRole.caption.font.weight(.medium))
                        .foregroundStyle(DesignColor.textSecondary)
                    if let category = card.category, !category.isEmpty {
                        Text(category)
                            .font(TypographyRole.caption.font)
                            .foregroundStyle(DesignColor.text)
                            .padding(.horizontal, Spacing.s)
                            .padding(.vertical, Spacing.xs / 2)
                            .background(Capsule().fill(card.lane.boardColor.opacity(0.15)))
                    }

                    Spacer(minLength: 0)
                }

                if let reason = card.reason, !reason.isEmpty {
                    Text("理由：\(reason)")
                        .font(TypographyRole.caption.font)
                        .foregroundStyle(DesignColor.textSecondary)
                        .fixedSize(horizontal: false, vertical: true)
                        .textSelection(.enabled)
                }

                if card.uncertain {
                    Text("模型拿不准，请人工确认")
                        .font(TypographyRole.caption.font.weight(.medium))
                        .foregroundStyle(DesignColor.text)
                        .padding(.horizontal, Spacing.s)
                        .padding(.vertical, Spacing.xs / 2)
                        .background(Capsule().fill(NoticeLevel.warning.color.opacity(0.15)))
                }
            }
        }
    }

    private var actions: some View {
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
        .focused($actionsFocused)
        .help("把这条改判到别的泳道")
        .accessibilityLabel("改判消息 \(card.seq)")
    }
}

private extension Lane {
    var boardColor: Color {
        switch self {
        case .forward: return DesignColor.laneForward
        case .digest: return DesignColor.laneDigest
        case .deferred: return DesignColor.laneDeferred
        case .ignore: return DesignColor.laneIgnored
        }
    }
}
