import SwiftUI
import QunshaoEngine

/// 分析（第 4 步）：任务状态、草稿审视、采纳。
/// 草稿规则一律停用；启用是明确动作，采纳由服务端落库。
struct AnalysisView: View {
    @ObservedObject var model: EngineViewModel

    @State private var status = AnalysisStatus.empty
    @State private var record: AnalysisRecord?
    @State private var stats: ReviewStats?
    @State private var selectedRuleIdxs: Set<Int> = []
    @State private var applyProfile = true
    @State private var enableNow = false
    @State private var loading = false
    @State private var errorText: String?
    @State private var notice: String?
    @State private var confirmAccept = false
    @State private var pollToken = UUID()

    private var running: Bool { status.job?.status == "running" }

    var body: some View {
        VStack(spacing: 0) {
            header
            Divider()
            ScrollView {
                VStack(alignment: .leading, spacing: 16) {
                    if let notice {
                        Label(notice, systemImage: "checkmark.circle")
                            .foregroundStyle(.green)
                    }
                    if let errorText {
                        Label(errorText, systemImage: "exclamationmark.triangle.fill")
                            .foregroundStyle(.red)
                    }
                    startPanel
                    if running { runningPanel }
                    if let job = status.job, job.status == "failed" {
                        Text("上次分析失败：\(job.error.isEmpty ? "未知错误" : job.error)。可以回到「训练」页重新发起。")
                            .font(.callout)
                            .foregroundStyle(.red)
                    }
                    if status.latest == nil {
                        Text("还没有分析结果。先到「看板」或「训练」页确认样本，再开始分析。")
                            .font(.callout)
                            .foregroundStyle(.secondary)
                    }
                    if let record { draftPanels(record) }
                }
                .padding(16)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .task { await load(initial: true) }
        .onReceive(NotificationCenter.default.publisher(for: .qunshaoEngineReady)) { _ in
            Task { await load(initial: false) }
        }
        .task(id: pollToken) { await pollIfNeeded() }
        .confirmationDialog("采纳这次分析？", isPresented: $confirmAccept, titleVisibility: .visible) {
            Button("采纳所选规则并保存画像") { Task { await accept() } }
            Button("取消", role: .cancel) {}
        } message: {
            Text("采纳不可撤销；若对规则不满意，可以先不采纳，或在「机制」页停用/删除。")
        }
    }

    private var header: some View {
        HStack(spacing: 12) {
            Text("分析")
                .font(.headline)
            Text("模型读你亲手确认过的样本，提炼画像和筛选规则。草稿一律停用。")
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
        GroupBox(label: Text("从你的调整中提炼规则")) {
            VStack(alignment: .leading, spacing: 10) {
                if let stats {
                    Text("已有 \(stats.learnable) 条可学习样本 / 至少 \(stats.minConfirmed) 条")
                        .font(.callout)
                        .foregroundStyle(stats.learnable >= stats.minConfirmed ? Color.secondary : Color.orange)
                }
                Text("分析只读你在看板上亲手确认过的样本（一键同意不算）。没有采样会话也可以直接分析。")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                HStack {
                    Button("开始分析") { Task { await start() } }
                        .disabled(running || loading || (stats.map { $0.learnable < $0.minConfirmed } ?? true))
                    if running {
                        Text("分析进行中…")
                            .foregroundStyle(.blue)
                    }
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(8)
        }
    }

    private var runningPanel: some View {
        GroupBox(label: Text("正在分析…")) {
            Text("任务 \(status.job?.id ?? "") 运行中，通常需要 30–90 秒。")
                .font(.callout)
                .foregroundStyle(.secondary)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(8)
        }
    }

    @ViewBuilder
    private func draftPanels(_ a: AnalysisRecord) -> some View {
        GroupBox(label: Text("个人画像")) {
            VStack(alignment: .leading, spacing: 8) {
                Text("基于你确认的 \(a.inputCount) 条样本")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                Text(a.profile.isEmpty ? "（这次没有生成画像）" : a.profile)
                    .font(.callout)
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            .padding(8)
        }

        GroupBox(label: Text("规则草稿（\(a.rules.count) 条）")) {
            VStack(alignment: .leading, spacing: 10) {
                Text(a.accepted ? "已采纳" : "勾选要创建的规则；草稿默认停用，启用是单独的动作")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                if a.rules.isEmpty {
                    Text("这次没有提炼出规则。")
                        .foregroundStyle(.secondary)
                }
                ForEach(Array(a.rules.enumerated()), id: \.offset) { index, rule in
                    RuleDraftRow(rule: rule,
                                 isSelected: selectedRuleIdxs.contains(index),
                                 selectionDisabled: a.accepted) {
                        toggle(index)
                    }
                }
            }
            .padding(8)
        }

        if !a.accepted {
            GroupBox(label: Text("采纳这次分析")) {
                VStack(alignment: .leading, spacing: 10) {
                    Toggle("把新画像写入 profile.md（下一次判定起生效）", isOn: $applyProfile)
                    Toggle("创建后立即启用所选规则（默认停用，可稍后在「机制」页开启）", isOn: $enableNow)
                    Button("采纳所选规则并保存画像") { confirmAccept = true }
                        .disabled(loading || selectedRuleIdxs.isEmpty)
                }
                .padding(8)
            }
        } else {
            Text("这次分析已于 \(Self.timeText(a.acceptedAt)) 采纳。规则可在「机制」页管理。")
                .font(.callout)
                .foregroundStyle(.green)
        }
    }

    // MARK: - 数据与动作

    private func load(initial: Bool = false) async {
        loading = true
        defer { loading = false }
        do {
            status = try await model.getAnalysisStatus()
            stats = try await model.getReviewStats(scopeHours: 0)
            if let latest = status.latest {
                let newRecord = try await model.getAnalysis(id: latest.id)
                record = newRecord
                if selectedRuleIdxs.isEmpty && !newRecord.accepted {
                    selectedRuleIdxs = Set(0..<newRecord.rules.count)
                }
            } else {
                record = nil
                selectedRuleIdxs = []
            }
            errorText = nil
        } catch {
            errorText = error.localizedDescription
        }
    }

    private func pollIfNeeded() async {
        while !Task.isCancelled {
            guard running else { return }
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
            _ = try await model.startAnalysis(sessionID: nil)
            notice = "分析已开始"
            errorText = nil
            pollToken = UUID()
            await load()
        } catch { errorText = error.localizedDescription }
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
            errorText = nil
            await load()
        } catch { errorText = error.localizedDescription }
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
        HStack(alignment: .top, spacing: 10) {
            Toggle("", isOn: Binding(get: { isSelected }, set: { _ in onToggle() }))
                .toggleStyle(.checkbox)
                .labelsHidden()
                .disabled(selectionDisabled)
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 6) {
                    Text(RuleKindText.name(rule.kind))
                        .font(.caption2.weight(.semibold))
                        .padding(.horizontal, 6)
                        .padding(.vertical, 1)
                        .background(Color.blue.opacity(0.12))
                        .clipShape(Capsule())
                    Text(rule.title.isEmpty ? rule.pattern : rule.title)
                        .font(.callout.weight(.medium))
                    if rule.pattern.isEmpty {
                        Text("（未命名规则）")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                    if rule.invalid {
                        Text("正则无效（采纳时会跳过）")
                            .font(.caption2)
                            .foregroundStyle(.red)
                    }
                }
                if !rule.description.isEmpty { Text(rule.description).font(.caption) }
                if !rule.condition.isEmpty { Text("条件：\(rule.condition)").font(.caption) }
                if !rule.exception.isEmpty { Text("例外：\(rule.exception)").font(.caption) }
                if !rule.pattern.isEmpty {
                    Text("正则：\(rule.pattern)")
                        .font(.caption.monospaced())
                        .textSelection(.enabled)
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(8)
        .background(Color(nsColor: .controlBackgroundColor).opacity(0.55))
        .clipShape(RoundedRectangle(cornerRadius: 6))
    }
}
