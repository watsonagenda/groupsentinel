import SwiftUI
import QunshaoEngine
import QunshaoDesign

/// 训练（第 4 步）：开始 / 收集 / 停止 / 放弃 / 会话内逐条确认。
/// 业务门槛由服务端裁决：dry_run、LLM 状态、最少确认数、采样参数。
struct TrainingView: View {
    @ObservedObject var model: EngineViewModel
    let onAnalysisStarted: (AnalysisStartAck) -> Void

    @State private var polling = TrainingPollingState()
    @State private var config: ConfigSnapshot?
    @State private var cards: [Card] = []
    @State private var targetCount = 0
    @State private var targetHours = 0
    @State private var loading = false
    @State private var errorText: String?
    @State private var actionError: String?
    @State private var notice: String?
    @State private var confirmAbandon = false
    @State private var pollToken = UUID()
    @State private var dataLoaded = false

    init(model: EngineViewModel, onAnalysisStarted: @escaping (AnalysisStartAck) -> Void = { _ in }) {
        _model = ObservedObject(wrappedValue: model)
        self.onAnalysisStarted = onAnalysisStarted
    }

    private var train: TrainStatus { polling.status }

    private var failure: LoadFailurePresentation {
        LoadFailurePresentation(hasData: dataLoaded, message: errorText)
    }

    private var session: TrainSession? { train.session }
    private var isCollecting: Bool { session?.status == "collecting" }
    private var isReviewing: Bool { session?.status == "reviewing" }
    private var isAnalyzing: Bool { session?.status == "analyzing" }

    private var sessionLevel: NoticeLevel {
        if isCollecting || isAnalyzing { return .info }
        return isReviewing ? .success : .warning
    }

    /// 与 Web 面板一致：亲手确认、非批量、且已离开待定才算确认样本。
    private var confirmedCount: Int {
        cards.filter { $0.state == .confirmed && $0.labelBy != "webui-bulk" && $0.lane != .deferred }.count
    }

    private var canAnalyze: Bool {
        guard let cfg = config, isReviewing else { return false }
        return confirmedCount >= cfg.train.minConfirmed
    }

    var body: some View {
        VStack(spacing: 0) {
            if dataLoaded {
                if let message = failure.inlineMessage {
                    RefreshErrorBanner(message: message) {
                        Task { await loadAndStartPolling(initial: false) }
                    }
                    Divider()
                }
                ScrollView {
                    VStack(alignment: .leading, spacing: Spacing.l) {
                        if let notice {
                            StatusNotice(
                                level: .success,
                                message: notice,
                                actionTitle: "知道了",
                                action: { self.notice = nil }
                            )
                        }
                        if let actionError {
                            StatusNotice(
                                level: .danger,
                                message: actionError,
                                actionTitle: "知道了",
                                action: { self.actionError = nil }
                            )
                        }
                        if let s = session {
                            sessionPanel(s)
                            if isReviewing || isAnalyzing {
                                reviewPanel
                            }
                        } else {
                            startPanel
                        }
                    }
                    .padding(Spacing.l)
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
            } else if let message = failure.blockingMessage {
                errorState(message)
            } else {
                ProgressView("正在读取训练状态…")
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                Button {
                    Task { await loadAndStartPolling(initial: false) }
                } label: {
                    Image(systemName: "arrow.clockwise")
                }
                .help("刷新训练")
                .accessibilityLabel("刷新训练")
                .disabled(loading)
            }
        }
        .task { await loadAndStartPolling(initial: true) }
        .onReceive(NotificationCenter.default.publisher(for: .qunshaoEngineReady)) { _ in
            Task { await loadAndStartPolling(initial: false) }
        }
        .task(id: pollToken) {
            await pollIfNeeded()
        }
        .confirmationDialog("放弃这次采样？", isPresented: $confirmAbandon, titleVisibility: .visible) {
            Button("放弃", role: .destructive) { Task { await abandon() } }
            Button("再想想", role: .cancel) {}
        } message: {
            Text("已收集的消息仍保留在库里，但不会进入确认流程。")
        }
    }

    // MARK: - 内容

    private var startPanel: some View {
        DesignCard {
            VStack(alignment: .leading, spacing: Spacing.m) {
                Text("开始一次新的采样")
                    .font(TypographyRole.heading.font)
                    .foregroundStyle(DesignColor.text)
                Text("采样期间消息只入库、判定一律不转发（代码级硬约束），结束后逐条确认。")
                    .font(TypographyRole.body.font)
                    .foregroundStyle(DesignColor.textSecondary)
                if let cfg = config {
                    if !cfg.dryRun {
                        Text("当前不是演练模式。请先到「设置」开启演练模式（dry_run=true）再开始采样。")
                            .font(TypographyRole.body.font)
                            .foregroundStyle(DesignColor.warning)
                    }
                    if cfg.llm.provider == "off" {
                        Text("模型服务已关闭，采样没有意义。请先到「设置」启用模型服务。")
                            .font(TypographyRole.body.font)
                            .foregroundStyle(DesignColor.danger)
                    }
                }
                HStack(spacing: Spacing.l) {
                    Stepper(value: $targetCount, in: 10...max(10, config?.train.maxCount ?? 5000), step: 10) {
                        LabeledContent("采样条数") {
                            Text("\(targetCount)")
                                .monospacedDigit()
                        }
                    }
                    Stepper(value: $targetHours, in: 1...8760) {
                        LabeledContent("最长时长（小时）") {
                            Text("\(targetHours)")
                                .monospacedDigit()
                        }
                    }
                }
                HStack {
                    Button("开始采样") { Task { await start() } }
                        .disabled(loading || targetCount < 10 || targetHours < 1)
                    if let s = session, s.status == "done" {
                        Text("上一次采样 \(s.id) 已完成，可在「规则」页查看它产出的规则。")
                            .font(TypographyRole.caption.font)
                            .foregroundStyle(DesignColor.textSecondary)
                    }
                }
            }
        }
    }

    private func sessionPanel(_ s: TrainSession) -> some View {
        DesignCard {
            VStack(alignment: .leading, spacing: Spacing.m) {
                HStack(spacing: Spacing.s) {
                    DesignStatusDot(level: sessionLevel)
                    Text(isCollecting ? "正在收集样本" : "会话 \(s.id)")
                        .font(TypographyRole.heading.font)
                        .foregroundStyle(DesignColor.text)
                }
                if isCollecting {
                    ProgressView(
                        value: min(Double(train.collected), Double(max(1, s.targetCount))),
                        total: Double(max(1, s.targetCount))
                    )
                    .progressViewStyle(.linear)
                    Text("\(train.collected) / \(s.targetCount) 条 · 最晚 \(s.targetHours) 小时后自动结束")
                        .font(TypographyRole.caption.font.monospacedDigit())
                        .foregroundStyle(DesignColor.textSecondary)
                    Text("会话 \(s.id) 开始于 \(Self.timeText(s.startedAt))。这期间判定只记录，绝不外发。")
                        .font(TypographyRole.caption.font)
                        .foregroundStyle(DesignColor.textSecondary)
                } else if isAnalyzing {
                    Text("分析已开始，结果可在上方切换到「分析与采纳」查看。")
                        .font(TypographyRole.body.font)
                        .foregroundStyle(NoticeLevel.info.color)
                }
                if isCollecting || isReviewing {
                    HStack {
                        if isCollecting {
                            Button("提前结束，进入确认") { Task { await stop() } }
                        }
                        Button("放弃这次采样") { confirmAbandon = true }
                            .foregroundStyle(DesignColor.danger)
                    }
                }
            }
        }
    }

    private var reviewPanel: some View {
        VStack(alignment: .leading, spacing: Spacing.m) {
            DesignCard {
                VStack(alignment: .leading, spacing: Spacing.m) {
                    Text("确认样本")
                        .font(TypographyRole.heading.font)
                        .foregroundStyle(DesignColor.text)
                    Text("已确认 \(confirmedCount) 条 / 至少需要 \(config?.train.minConfirmed ?? 0) 条")
                        .font(TypographyRole.caption.font.monospacedDigit())
                        .foregroundStyle(DesignColor.textSecondary)
                    ProgressView(
                        value: Double(confirmedCount),
                        total: Double(max(1, config?.train.minConfirmed ?? 1))
                    )
                    .progressViewStyle(.linear)
                    Text("逐条改判；这些操作只写服务端，壳不替你判断样本是否足够。")
                        .font(TypographyRole.caption.font)
                        .foregroundStyle(DesignColor.textSecondary)
                    HStack {
                        Button("开始分析") { Task { await startAnalysis() } }
                            .disabled(!canAnalyze || loading)
                        if isAnalyzing {
                            Text("分析进行中…")
                                .font(TypographyRole.body.font)
                                .foregroundStyle(NoticeLevel.info.color)
                        }
                        Spacer()
                        Button("刷新") {
                            Task { await loadAndStartPolling(initial: false) }
                        }
                            .disabled(loading)
                    }
                }
            }

            Text("会话内卡片")
                .font(TypographyRole.heading.font)
                .foregroundStyle(DesignColor.text)
            LazyVStack(alignment: .leading, spacing: Spacing.m) {
                if cards.isEmpty {
                    Text("这个会话还没有可显示的样本。")
                        .font(TypographyRole.body.font)
                        .foregroundStyle(DesignColor.textSecondary)
                }
                ForEach(cards.sorted { $0.seq > $1.seq }) { card in
                    TrainingCardRow(card: card) { lane in
                        Task { await review(card.seq, to: lane) }
                    }
                }
            }
        }
    }

    private func errorState(_ message: String) -> some View {
        UnavailableState(
            systemImage: "wifi.exclamationmark",
            title: "训练没能取到数据",
            message: message,
            actionTitle: "重试",
            action: { Task { await loadAndStartPolling(initial: true) } }
        )
    }

    // MARK: - 数据与动作

    private func loadAndStartPolling(initial: Bool) async {
        await load(initial: initial)
        if polling.needsPolling {
            pollToken = UUID()
        }
    }

    private func load(initial: Bool = false) async {
        loading = true
        defer { loading = false }
        do {
            let t = try await model.getTrain()
            polling.refreshSucceeded(t)
            dataLoaded = true
            if config == nil || initial {
                config = try await model.getConfig()
            }
            if let cfg = config {
                if initial || targetCount < 10 {
                    targetCount = max(10, min(cfg.train.targetCount, cfg.train.maxCount == 0 ? 5000 : cfg.train.maxCount))
                }
                if initial || targetHours < 1 { targetHours = max(1, cfg.train.targetHours) }
            }
            if let id = t.session?.id {
                cards = (try await model.getCards(sessionID: id)).cards
            } else {
                cards = []
            }
            errorText = nil
        } catch {
            polling.refreshFailed()
            errorText = error.localizedDescription
        }
    }

    private func pollIfNeeded() async {
        while !Task.isCancelled {
            guard polling.needsPolling else { return }
            do { try await Task.sleep(nanoseconds: 5_000_000_000) } catch { return }
            await load()
        }
    }

    private func start() async {
        do {
            polling.startAccepted(
                try await model.startTrain(targetCount: targetCount, targetHours: targetHours)
            )
            notice = "采样已开始"
            actionError = nil
            await load()
            if polling.needsPolling {
                pollToken = UUID()
            }
        } catch { actionError = error.localizedDescription }
    }

    private func stop() async {
        do {
            polling.refreshSucceeded(try await model.stopTrain())
            notice = "已进入确认"
            actionError = nil
            await load()
        } catch { actionError = error.localizedDescription }
    }

    private func abandon() async {
        do {
            polling.refreshSucceeded(try await model.abandonTrain())
            notice = "采样已放弃"
            cards = []
            actionError = nil
            await load()
        } catch { actionError = error.localizedDescription }
    }

    private func review(_ seq: Int64, to lane: Lane) async {
        do {
            _ = try await model.postReview(seq: seq, lane: lane)
            actionError = nil
            await load()
        } catch { actionError = error.localizedDescription }
    }

    private func startAnalysis() async {
        guard let session else { return }
        do {
            let ack = try await model.startAnalysis(sessionID: session.id)
            if let updated = ack.train {
                polling.refreshSucceeded(updated)
            }
            notice = "分析已开始，完成后会显示在「分析与采纳」"
            actionError = nil
            if ack.started {
                onAnalysisStarted(ack)
            } else {
                await load()
                if polling.needsPolling {
                    pollToken = UUID()
                }
            }
        } catch { actionError = error.localizedDescription }
    }

    private static func timeText(_ timestamp: Int64) -> String {
        timestamp <= 0 ? "未知" : Date(timeIntervalSince1970: TimeInterval(timestamp)).formatted()
    }
}

private struct TrainingCardRow: View {
    let card: Card
    let onReview: (Lane) -> Void

    var body: some View {
        DesignCard {
            VStack(alignment: .leading, spacing: Spacing.s) {
                HStack(spacing: Spacing.s) {
                    Text("#\(card.seq)")
                        .font(TypographyRole.caption.font.weight(.semibold).monospacedDigit())
                        .foregroundStyle(DesignColor.textSecondary)
                    Text(card.state == .confirmed ? "已确认" : "模型建议")
                        .font(TypographyRole.caption.font)
                        .padding(.horizontal, Spacing.s)
                        .padding(.vertical, 1)
                        .background(
                            Capsule().fill(
                                (card.state == .confirmed ? NoticeLevel.success : NoticeLevel.info).color.opacity(0.10)
                            )
                        )
                    if card.uncertain {
                        Text("拿不准")
                            .font(TypographyRole.caption.font)
                            .foregroundStyle(NoticeLevel.warning.color)
                    }
                    Spacer()
                    Picker("", selection: Binding(get: { card.lane }, set: { onReview($0) })) {
                        ForEach(BoardModel.laneOrder, id: \.self) { lane in
                            Text(LaneText.name(lane)).tag(lane)
                        }
                    }
                    .labelsHidden()
                    .frame(width: 128)
                }
                Text(card.text)
                    .font(TypographyRole.body.font)
                    .foregroundStyle(DesignColor.text)
                    .lineLimit(4)
                    .fixedSize(horizontal: false, vertical: true)
                    .textSelection(.enabled)
                if let reason = card.reason, !reason.isEmpty {
                    Text("模型理由：\(reason)")
                        .font(TypographyRole.caption.font)
                        .foregroundStyle(DesignColor.textSecondary)
                }
            }
        }
    }
}
