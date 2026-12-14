import SwiftUI
import QunshaoEngine

/// 训练（第 4 步）：开始 / 收集 / 停止 / 放弃 / 会话内逐条确认。
/// 业务门槛由服务端裁决：dry_run、LLM 状态、最少确认数、采样参数。
struct TrainingView: View {
    @ObservedObject var model: EngineViewModel

    @State private var train = TrainStatus.empty
    @State private var config: ConfigSnapshot?
    @State private var cards: [Card] = []
    @State private var targetCount = 0
    @State private var targetHours = 0
    @State private var loading = false
    @State private var errorText: String?
    @State private var notice: String?
    @State private var confirmAbandon = false
    @State private var pollToken = UUID()

    private var session: TrainSession? { train.session }
    private var isCollecting: Bool { session?.status == "collecting" }
    private var isReviewing: Bool { session?.status == "reviewing" }
    private var isAnalyzing: Bool { session?.status == "analyzing" }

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
            header
            Divider()
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    if let notice {
                        Label(notice, systemImage: "checkmark.circle")
                            .font(.callout)
                            .foregroundStyle(.green)
                    }
                    if let errorText {
                        Label(errorText, systemImage: "exclamationmark.triangle.fill")
                            .font(.callout)
                            .foregroundStyle(.red)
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
                .padding(16)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .task { await load(initial: true) }
        .onReceive(NotificationCenter.default.publisher(for: .qunshaoEngineReady)) { _ in
            Task { await load(initial: false) }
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

    private var header: some View {
        HStack(spacing: 12) {
            Text("训练")
                .font(.headline)
            Text("AI 先分一遍；你确认足够后，再让它总结筛选机制。")
                .font(.footnote)
                .foregroundStyle(.secondary)
            Spacer()
            Button("刷新") { pollToken = UUID() }
                .disabled(loading)
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 10)
    }

    private var startPanel: some View {
        GroupBox(label: Text("开始一次新的采样")) {
            VStack(alignment: .leading, spacing: 12) {
                Text("采样期间消息只入库、判定一律不转发（代码级硬约束），结束后逐条确认。")
                    .font(.callout)
                    .foregroundStyle(.secondary)
                if let cfg = config {
                    if !cfg.dryRun {
                        Text("当前不是演练模式。请先到「设置」开启演练模式（dry_run=true）再开始采样。")
                            .font(.callout)
                            .foregroundStyle(.orange)
                    }
                    if cfg.llm.provider == "off" {
                        Text("LLM 未启用（provider=off），采样没有意义。请先在 config.yaml 里启用模型。")
                            .font(.callout)
                            .foregroundStyle(.red)
                    }
                }
                HStack(spacing: 16) {
                    Stepper(value: $targetCount, in: 10...max(10, config?.train.maxCount ?? 5000), step: 10) {
                        LabeledContent("采样条数", value: "\(targetCount)")
                    }
                    Stepper(value: $targetHours, in: 1...8760) {
                        LabeledContent("最长时长（小时）", value: "\(targetHours)")
                    }
                }
                HStack {
                    Button("开始采样") { Task { await start() } }
                        .disabled(loading || targetCount < 10 || targetHours < 1)
                    if let s = session, s.status == "done" {
                        Text("上一次采样 \(s.id) 已完成，可在「机制」页查看它产出的规则。")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(8)
        }
    }

    private func sessionPanel(_ s: TrainSession) -> some View {
        GroupBox(label: Text(isCollecting ? "正在收集样本" : "会话 \(s.id)")) {
            VStack(alignment: .leading, spacing: 10) {
                if isCollecting {
                    ProgressView(value: min(Double(train.collected), Double(max(1, s.targetCount))),
                                 total: Double(max(1, s.targetCount)))
                    Text("\(train.collected) / \(s.targetCount) 条 · 最晚 \(s.targetHours) 小时后自动结束")
                        .font(.callout)
                    Text("会话 \(s.id) 开始于 \(Self.timeText(s.startedAt))。这期间判定只记录，绝不外发。")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                } else if isAnalyzing {
                    Text("分析已开始，结果在「分析」页。")
                        .font(.callout)
                        .foregroundStyle(.blue)
                }
                if isCollecting || isReviewing {
                    HStack {
                        if isCollecting {
                            Button("提前结束，进入确认") { Task { await stop() } }
                        }
                        Button("放弃这次采样") { confirmAbandon = true }
                            .foregroundStyle(.red)
                    }
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(8)
        }
    }

    private var reviewPanel: some View {
        VStack(alignment: .leading, spacing: 10) {
            GroupBox(label: Text("确认样本（已确认 \(confirmedCount) 条 / 至少需要 \(config?.train.minConfirmed ?? 0) 条）")) {
                VStack(alignment: .leading, spacing: 10) {
                    Text("逐条改判；这些操作只写服务端，壳不替你判断样本是否足够。")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    HStack {
                        Button("开始分析") { Task { await startAnalysis() } }
                            .disabled(!canAnalyze || loading)
                        if isAnalyzing {
                            Text("分析进行中…")
                                .foregroundStyle(.blue)
                        }
                        Spacer()
                        Button("刷新") { pollToken = UUID() }
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(8)
            }

            Text("会话内卡片")
                .font(.headline)
            LazyVStack(alignment: .leading, spacing: 8) {
                if cards.isEmpty {
                    Text("这个会话还没有可显示的样本。")
                        .foregroundStyle(.secondary)
                }
                ForEach(cards.sorted { $0.seq > $1.seq }) { card in
                    TrainingCardRow(card: card) { lane in
                        Task { await review(card.seq, to: lane) }
                    }
                }
            }
        }
    }

    // MARK: - 数据与动作

    private func load(initial: Bool = false) async {
        loading = true
        defer { loading = false }
        do {
            let t = try await model.getTrain()
            train = t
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
            errorText = error.localizedDescription
        }
    }

    private func pollIfNeeded() async {
        while !Task.isCancelled {
            let active = isCollecting || isAnalyzing
            if !active { return }
            do { try await Task.sleep(nanoseconds: 5_000_000_000) } catch { return }
            await load()
        }
    }

    private func start() async {
        do {
            train = try await model.startTrain(targetCount: targetCount, targetHours: targetHours)
            notice = "采样已开始"
            errorText = nil
            pollToken = UUID()
            await load()
        } catch { errorText = error.localizedDescription }
    }

    private func stop() async {
        do {
            train = try await model.stopTrain()
            notice = "已进入确认"
            errorText = nil
            await load()
        } catch { errorText = error.localizedDescription }
    }

    private func abandon() async {
        do {
            train = try await model.abandonTrain()
            notice = "采样已放弃"
            cards = []
            errorText = nil
            await load()
        } catch { errorText = error.localizedDescription }
    }

    private func review(_ seq: Int64, to lane: Lane) async {
        do {
            _ = try await model.postReview(seq: seq, lane: lane)
            errorText = nil
            await load()
        } catch { errorText = error.localizedDescription }
    }

    private func startAnalysis() async {
        guard let session else { return }
        do {
            _ = try await model.startAnalysis(sessionID: session.id)
            notice = "分析已开始，完成后会出现在「分析」页"
            errorText = nil
            pollToken = UUID()
            await load()
        } catch { errorText = error.localizedDescription }
    }

    private static func timeText(_ timestamp: Int64) -> String {
        timestamp <= 0 ? "未知" : Date(timeIntervalSince1970: TimeInterval(timestamp)).formatted()
    }
}

private struct TrainingCardRow: View {
    let card: Card
    let onReview: (Lane) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 8) {
                Text("#\(card.seq)")
                    .font(.caption.weight(.semibold))
                    .foregroundStyle(.secondary)
                Text(card.state == .confirmed ? "已确认" : "模型建议")
                    .font(.caption2)
                    .padding(.horizontal, 6)
                    .padding(.vertical, 1)
                    .background((card.state == .confirmed ? Color.green : Color.blue).opacity(0.14))
                    .clipShape(Capsule())
                if card.uncertain {
                    Text("拿不准")
                        .font(.caption2)
                        .foregroundStyle(.orange)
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
                .font(.callout)
                .lineLimit(4)
                .fixedSize(horizontal: false, vertical: true)
                .textSelection(.enabled)
            if let reason = card.reason, !reason.isEmpty {
                Text("模型理由：\(reason)")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
        }
        .padding(10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color(nsColor: .controlBackgroundColor).opacity(0.6))
        .clipShape(RoundedRectangle(cornerRadius: 6))
    }
}
