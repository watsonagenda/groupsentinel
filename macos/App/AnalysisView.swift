import SwiftUI
import QunshaoEngine
import QunshaoDesign

/// 分析（第 4 步）：任务状态、草稿审视、采纳。
/// 草稿规则一律停用；启用是明确动作，采纳由服务端落库。
struct AnalysisView: View {
    @ObservedObject var model: EngineViewModel
    @Binding var polling: AnalysisPollingState

    @State private var record: AnalysisRecord?
    @State private var stats: ReviewStats?
    @State private var selectedRuleIdxs: Set<Int> = []
    @State private var applyProfile = true
    @State private var enableNow = false
    @State private var loading = false
    @State private var errorText: String?
    @State private var actionError: String?
    @State private var notice: String?
    @State private var confirmAccept = false
    @State private var pollToken = UUID()
    @State private var dataLoaded = false

    private var failure: LoadFailurePresentation {
        LoadFailurePresentation(hasData: dataLoaded, message: errorText)
    }

    private var status: AnalysisStatus { polling.status }
    private var running: Bool { status.job?.status == "running" }
    private var needsPolling: Bool { polling.needsPolling }

    init(model: EngineViewModel, polling: Binding<AnalysisPollingState> = .constant(AnalysisPollingState())) {
        _model = ObservedObject(wrappedValue: model)
        _polling = polling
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
                                level: .warning,
                                message: actionError,
                                actionTitle: "知道了",
                                action: { self.actionError = nil }
                            )
                        }
                        startPanel
                        if running { runningPanel }
                        if let job = status.job, job.status == "failed" {
                            StatusNotice(
                                level: .danger,
                                message: "上次分析失败：\(job.error.isEmpty ? "未知错误" : job.error)。可以回到「采样与纠正」重新发起。"
                            )
                        }
                        if status.latest == nil {
                            Text("还没有分析结果。先在「看板」纠正样本，或从「采样与纠正」完成一轮采样，再开始分析。")
                                .font(TypographyRole.body.font)
                                .foregroundStyle(DesignColor.textSecondary)
                        }
                        if let record { draftPanels(record) }
                    }
                    .padding(Spacing.l)
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
            } else if let message = failure.blockingMessage {
                errorState(message)
            } else {
                ProgressView("正在读取分析状态…")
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
                .help("刷新分析")
                .accessibilityLabel("刷新分析")
                .disabled(loading)
            }
        }
        .task { await loadAndStartPolling(initial: true) }
        .onReceive(NotificationCenter.default.publisher(for: .qunshaoEngineReady)) { _ in
            Task { await loadAndStartPolling(initial: false) }
        }
        .task(id: pollToken) { await pollIfNeeded() }
        .confirmationDialog("采纳这次分析？", isPresented: $confirmAccept, titleVisibility: .visible) {
            Button("采纳所选规则并保存画像") { Task { await accept() } }
            Button("取消", role: .cancel) {}
        } message: {
            Text("采纳不可撤销；若对规则不满意，可以先不采纳，或在「规则」列表停用/删除。")
        }
    }

    private var startPanel: some View {
        DesignCard {
            VStack(alignment: .leading, spacing: Spacing.m) {
                Text("从你的调整中提炼规则")
                    .font(TypographyRole.heading.font)
                    .foregroundStyle(DesignColor.text)
                if let stats {
                    Text("已有 \(stats.learnable) 条可学习样本 / 至少 \(stats.minConfirmed) 条")
                        .font(TypographyRole.title.font.monospacedDigit())
                        .foregroundStyle(
                            stats.learnable >= stats.minConfirmed
                                ? DesignColor.textSecondary
                                : DesignColor.warning
                        )
                }
                Text("分析只读你在看板上亲手确认过的样本（一键同意不算）。没有采样会话也可以直接分析。")
                    .font(TypographyRole.caption.font)
                    .foregroundStyle(DesignColor.textSecondary)
                HStack {
                    Button("开始分析") { Task { await start() } }
                        .disabled(running || loading || (stats.map { $0.learnable < $0.minConfirmed } ?? true))
                    if running {
                        Text("分析进行中…")
                            .font(TypographyRole.body.font)
                            .foregroundStyle(NoticeLevel.info.color)
                    }
                }
            }
        }
    }

    private var runningPanel: some View {
        DesignCard {
            VStack(alignment: .leading, spacing: Spacing.m) {
                Text("正在分析…")
                    .font(TypographyRole.heading.font)
                    .foregroundStyle(DesignColor.text)
                HStack(spacing: Spacing.s) {
                    ProgressView()
                        .controlSize(.small)
                    Text("任务 \(status.job?.id ?? "") 运行中，通常需要 30–90 秒。")
                        .font(TypographyRole.body.font)
                        .foregroundStyle(DesignColor.textSecondary)
                }
            }
        }
    }

    @ViewBuilder
    private func draftPanels(_ a: AnalysisRecord) -> some View {
        DesignCard {
            VStack(alignment: .leading, spacing: Spacing.m) {
                Text("个人画像")
                    .font(TypographyRole.heading.font)
                    .foregroundStyle(DesignColor.text)
                Text("基于你确认的 \(a.inputCount) 条样本")
                    .font(TypographyRole.caption.font.monospacedDigit())
                    .foregroundStyle(DesignColor.textSecondary)
                Text(a.profile.isEmpty ? "（这次没有生成画像）" : a.profile)
                    .font(TypographyRole.body.font)
                    .foregroundStyle(DesignColor.text)
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
        }

        DesignCard {
            VStack(alignment: .leading, spacing: Spacing.m) {
                Text("规则草稿（\(a.rules.count) 条）")
                    .font(TypographyRole.heading.font.monospacedDigit())
                    .foregroundStyle(DesignColor.text)
                Text(a.accepted ? "已采纳" : "勾选要创建的规则；草稿默认停用，启用是单独的动作")
                    .font(TypographyRole.caption.font)
                    .foregroundStyle(DesignColor.textSecondary)
                if a.rules.isEmpty {
                    Text("这次没有提炼出规则。")
                        .font(TypographyRole.body.font)
                        .foregroundStyle(DesignColor.textSecondary)
                }
                ForEach(Array(a.rules.enumerated()), id: \.offset) { index, rule in
                    RuleDraftRow(
                        rule: rule,
                        isSelected: selectedRuleIdxs.contains(index),
                        selectionDisabled: a.accepted
                    ) {
                        toggle(index)
                    }
                }
            }
        }

        if !a.accepted {
            DesignCard {
                VStack(alignment: .leading, spacing: Spacing.m) {
                    Text("采纳这次分析")
                        .font(TypographyRole.heading.font)
                        .foregroundStyle(DesignColor.text)
                    Toggle("把新画像写入 profile.md（下一次判定起生效）", isOn: $applyProfile)
                    Toggle("创建后立即启用所选规则（默认停用，可稍后在「规则」列表开启）", isOn: $enableNow)
                    Button("采纳所选规则并保存画像") { confirmAccept = true }
                        .disabled(loading || selectedRuleIdxs.isEmpty)
                }
            }
        } else {
            StatusNotice(
                level: .success,
                message: "这次分析已于 \(Self.timeText(a.acceptedAt)) 采纳。规则可在「规则」列表管理。"
            )
        }
    }

    private func errorState(_ message: String) -> some View {
        UnavailableState(
            systemImage: "wifi.exclamationmark",
            title: "分析没能取到数据",
            message: message,
            actionTitle: "重试",
            action: { Task { await loadAndStartPolling(initial: true) } }
        )
    }

    // MARK: - 数据与动作

    private func loadAndStartPolling(initial: Bool) async {
        await load(initial: initial)
        if needsPolling {
            pollToken = UUID()
        }
    }

    private func load(initial: Bool = false) async {
        loading = true
        defer { loading = false }
        do {
            let fetchedStatus = try await model.getAnalysisStatus()
            let fetchedStats = try await model.getReviewStats(scopeHours: 0)
            var fetchedRecord: AnalysisRecord?
            if let latest = fetchedStatus.latest {
                let newRecord = try await model.getAnalysis(id: latest.id)
                fetchedRecord = newRecord
                if selectedRuleIdxs.isEmpty && !newRecord.accepted {
                    selectedRuleIdxs = Set(0..<newRecord.rules.count)
                }
            } else {
                selectedRuleIdxs = []
            }
            stats = fetchedStats
            record = fetchedRecord
            polling.refreshSucceeded(fetchedStatus)
            dataLoaded = true
            errorText = nil
        } catch {
            polling.refreshFailed()
            errorText = error.localizedDescription
        }
    }

    private func pollIfNeeded() async {
        while !Task.isCancelled {
            guard needsPolling else { return }
            do { try await Task.sleep(nanoseconds: 3_000_000_000) } catch { return }
            await load()
        }
    }

    private func toggle(_ index: Int) {
        if selectedRuleIdxs.contains(index) {
            selectedRuleIdxs.remove(index)
        } else {
            selectedRuleIdxs.insert(index)
        }
    }

    private func start() async {
        do {
            let ack = try await model.startAnalysis(sessionID: nil)
            notice = "分析已开始"
            actionError = nil
            polling.startAccepted(ack)
            await loadAndStartPolling(initial: false)
        } catch { actionError = error.localizedDescription }
    }

    private func accept() async {
        guard let record else { return }
        do {
            let ack = try await model.acceptAnalysis(
                id: record.id,
                req: AnalysisAcceptRequest(
                    applyProfile: applyProfile,
                    ruleIdxs: Array(selectedRuleIdxs).sorted(),
                    enable: enableNow,
                    sessionID: record.sessionID))
            notice = "已采纳：画像\(ack.profileSaved ? "已更新" : "未改")，新建规则 \(ack.rulesCreated.count) 条"
            selectedRuleIdxs = []
            actionError = nil
            await load()
        } catch { actionError = error.localizedDescription }
    }

    private static func timeText(_ timestamp: Int64) -> String {
        timestamp <= 0 ? "未知" : Date(timeIntervalSince1970: TimeInterval(timestamp)).formatted()
    }
}

internal struct RuleDraftRow: View {
    let rule: RuleRecord
    let isSelected: Bool
    let selectionDisabled: Bool
    let onToggle: () -> Void

    var body: some View {
        HStack(alignment: .top, spacing: Spacing.m) {
            Toggle("", isOn: Binding(get: { isSelected }, set: { _ in onToggle() }))
                .toggleStyle(.checkbox)
                .labelsHidden()
                .disabled(selectionDisabled)
            VStack(alignment: .leading, spacing: Spacing.xs) {
                HStack(spacing: Spacing.s) {
                    Text(RuleKindText.name(rule.kind))
                        .font(TypographyRole.caption.font)
                        .padding(.horizontal, Spacing.s)
                        .padding(.vertical, 1)
                        .background(Capsule().fill(NoticeLevel.info.color.opacity(0.10)))
                    Text(rule.title.isEmpty ? rule.pattern : rule.title)
                        .font(TypographyRole.body.font.weight(.medium))
                        .foregroundStyle(DesignColor.text)
                    if rule.pattern.isEmpty {
                        Text("（未命名规则）")
                            .font(TypographyRole.caption.font)
                            .foregroundStyle(DesignColor.textSecondary)
                    }
                    if rule.invalid {
                        Text("正则无效（采纳时会跳过）")
                            .font(TypographyRole.caption.font)
                            .foregroundStyle(NoticeLevel.danger.color)
                    }
                }
                if !rule.description.isEmpty {
                    Text(rule.description)
                        .font(TypographyRole.caption.font)
                        .foregroundStyle(DesignColor.text)
                }
                if !rule.condition.isEmpty {
                    Text("条件：\(rule.condition)")
                        .font(TypographyRole.caption.font)
                        .foregroundStyle(DesignColor.textSecondary)
                }
                if !rule.exception.isEmpty {
                    Text("例外：\(rule.exception)")
                        .font(TypographyRole.caption.font)
                        .foregroundStyle(DesignColor.textSecondary)
                }
                if !rule.pattern.isEmpty {
                    Text("正则：\(rule.pattern)")
                        .font(TypographyRole.caption.font.monospaced())
                        .foregroundStyle(DesignColor.text)
                        .textSelection(.enabled)
                }
            }
        }
        .padding(.vertical, Spacing.xs)
    }
}
