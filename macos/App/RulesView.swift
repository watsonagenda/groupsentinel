import SwiftUI
import QunshaoEngine
import QunshaoDesign

/// 规则：个人画像、规则库、从纠正中学习、规则助理都在这一页完成。
struct RulesView: View {
    @ObservedObject var model: EngineViewModel

    @State private var rules: [RuleRecord] = []
    @State private var profileText = ""
    @State private var baselineProfile = ""
    @State private var loading = false
    @State private var errorText: String?
    @State private var actionError: String?
    @State private var notice: String?
    @State private var ruleToDelete: RuleRecord?
    @State private var dataLoaded = false
    @State private var showCreateRule = false
    @State private var showLearning = false
    @State private var confirmClearProfile = false

    // 助理
    @State private var assistantText = ""
    @State private var assistantBusy = false
    @State private var assistantResult: AssistantDraftResponse?

    private var failure: LoadFailurePresentation {
        LoadFailurePresentation(hasData: dataLoaded, message: errorText)
    }

    private var profileIsDirty: Bool {
        dataLoaded && profileText != baselineProfile
    }

    var body: some View {
        VStack(spacing: 0) {
            if dataLoaded {
                if let message = failure.inlineMessage {
                    RefreshErrorBanner(message: message) { Task { await load() } }
                    Divider()
                }
                ScrollView {
                    VStack(alignment: .leading, spacing: Spacing.xl) {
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
                        profilePanel
                        libraryPanel
                        learningPanel
                        assistantPanel
                    }
                    .padding(Spacing.l)
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
            } else if let message = failure.blockingMessage {
                errorState(message)
            } else {
                ProgressView("正在读取规则与画像…")
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .navigationTitle("规则")
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                Button {
                    Task { await load() }
                } label: {
                    Image(systemName: "arrow.clockwise")
                }
                .help("刷新规则")
                .accessibilityLabel("刷新规则")
                .disabled(loading)
            }
        }
        .task { await load() }
        .onReceive(NotificationCenter.default.publisher(for: .qunshaoEngineReady)) { _ in
            Task { await load() }
        }
        .sheet(isPresented: $showCreateRule) {
            RuleCreateSheet(model: model) {
                notice = "规则已创建并启用"
                actionError = nil
                Task { await refreshRules() }
            }
        }
        .sheet(isPresented: $showLearning, onDismiss: {
            Task { await refreshAfterLearning() }
        }) {
            LearningSheet(model: model)
        }
        .alert(item: $ruleToDelete) { rule in
            Alert(
                title: Text("删除这条规则？"),
                message: Text("\(rule.title.isEmpty ? rule.pattern : rule.title)\n删除后立即失效。"),
                primaryButton: .destructive(Text("删除")) { Task { await delete(rule) } },
                secondaryButton: .cancel(Text("取消"))
            )
        }
        .confirmationDialog(
            "清空生成画像？",
            isPresented: $confirmClearProfile,
            titleVisibility: .visible
        ) {
            Button("清空生成画像", role: .destructive) {
                Task { await clearProfile() }
            }
            Button("取消", role: .cancel) {}
        } message: {
            Text("清空后回退到 config.yaml 的基础兴趣描述，且无法撤销。")
        }
    }

    private var profilePanel: some View {
        DesignCard {
            VStack(alignment: .leading, spacing: Spacing.m) {
                Text("个人画像")
                    .font(TypographyRole.heading.font)
                    .foregroundStyle(DesignColor.text)
                Text("画像会随每次判定发送给你配置的模型服务；如果模型在云端，就会离开本机。")
                    .font(TypographyRole.caption.font)
                    .foregroundStyle(DesignColor.textSecondary)
                TextEditor(text: $profileText)
                    .font(TypographyRole.body.font)
                    .frame(minHeight: 110)
                    .overlay(
                        RoundedRectangle(cornerRadius: Radius.control)
                            .strokeBorder(DesignColor.separator, lineWidth: 1)
                    )
                HStack(spacing: Spacing.s) {
                    Button("保存画像") { Task { await saveProfile() } }
                    Button("清空生成画像", role: .destructive) {
                        confirmClearProfile = true
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(DesignColor.danger)
                    Spacer()
                }
            }
        }
    }

    private var libraryPanel: some View {
        DesignCard {
            VStack(alignment: .leading, spacing: Spacing.m) {
                HStack(spacing: Spacing.s) {
                    Text("规则列表（\(rules.count)）")
                        .font(TypographyRole.heading.font.monospacedDigit())
                        .foregroundStyle(DesignColor.text)
                    Spacer()
                    Button {
                        showCreateRule = true
                    } label: {
                        Label("新建规则", systemImage: "plus")
                    }
                }
                Text("drop 命中直接忽略、keep 命中直接送模型；hint 是自然语言提示，由模型解释执行。")
                    .font(TypographyRole.caption.font)
                    .foregroundStyle(DesignColor.textSecondary)
                if rules.isEmpty {
                    Text("还没有规则。可以手动新建，或让下面的规则助理把判断整理成停用草稿。")
                        .font(TypographyRole.body.font)
                        .foregroundStyle(DesignColor.textSecondary)
                }
                ForEach(rules) { rule in
                    RuleRow(
                        rule: rule,
                        onToggle: { Task { await toggle(rule) } },
                        onDelete: { ruleToDelete = rule },
                        onReplay: { Task { await replay(rule) } }
                    )
                }
            }
        }
    }

    private var learningPanel: some View {
        DesignCard {
            VStack(alignment: .leading, spacing: Spacing.m) {
                Text("从你的纠正中学习")
                    .font(TypographyRole.heading.font)
                    .foregroundStyle(DesignColor.text)
                Text("在一个窗口里完成采样、逐条确认、分析草稿与采纳。采样期间只记录，绝不外发。")
                    .font(TypographyRole.caption.font)
                    .foregroundStyle(DesignColor.textSecondary)
                Button("打开学习") { showLearning = true }
                    .buttonStyle(.borderedProminent)
            }
        }
    }

    private var assistantPanel: some View {
        DesignCard {
            VStack(alignment: .leading, spacing: Spacing.m) {
                Text("规则助理")
                    .font(TypographyRole.heading.font)
                    .foregroundStyle(DesignColor.text)
                Text("把说不清的情况写成自然语言，模型整理成规则提案；提案只保存为停用草稿，不会自动生效。")
                    .font(TypographyRole.caption.font)
                    .foregroundStyle(DesignColor.textSecondary)
                TextEditor(text: $assistantText)
                    .font(TypographyRole.body.font)
                    .frame(minHeight: 96)
                    .overlay(alignment: .topLeading) {
                        if assistantText.isEmpty {
                            Text("把复杂的情况讲清楚。例如：\n「淘宝客的群我基本不看，但里面出现『内部价』『返利』并带链接时，我会看一眼是不是自己要买的东西；纯口令和盖楼直接忽略。」")
                                .font(TypographyRole.body.font)
                                .foregroundStyle(DesignColor.textTertiary)
                                .padding(Spacing.s)
                                .allowsHitTesting(false)
                        }
                    }
                HStack(spacing: Spacing.s) {
                    Button("整理成规则") { Task { await assistantDraft() } }
                        .disabled(
                            assistantBusy
                                || assistantText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                        )
                    if assistantBusy {
                        ProgressView()
                            .controlSize(.small)
                        Text("模型整理中，最长可能需要 2 分钟…")
                            .font(TypographyRole.caption.font)
                            .foregroundStyle(DesignColor.textSecondary)
                    }
                }
                if let result = assistantResult {
                    if !result.reply.isEmpty {
                        Text(result.reply)
                            .font(TypographyRole.body.font)
                            .foregroundStyle(DesignColor.text)
                            .textSelection(.enabled)
                    }
                    ForEach(result.proposals) { proposal in
                        AssistantProposalRow(rule: proposal)
                    }
                    if !result.disclaimer.isEmpty {
                        Text(result.disclaimer)
                            .font(TypographyRole.caption.font)
                            .foregroundStyle(DesignColor.textSecondary)
                    }
                }
            }
        }
    }

    private func errorState(_ message: String) -> some View {
        UnavailableState(
            systemImage: "wifi.exclamationmark",
            title: "规则没能取到数据",
            message: message,
            actionTitle: "重试",
            action: { Task { await load() } }
        )
    }

    // MARK: - 数据与动作

    private func load() async {
        loading = true
        defer { loading = false }
        do {
            let nextRules = try await model.getRules().rules
            if !dataLoaded || !profileIsDirty {
                let nextProfile = try await model.getProfileText()
                profileText = nextProfile
                baselineProfile = nextProfile
            }
            rules = nextRules
            dataLoaded = true
            errorText = nil
        } catch {
            errorText = error.localizedDescription
        }
    }

    @discardableResult
    private func refreshRules() async -> Bool {
        do {
            rules = try await model.getRules().rules
            errorText = nil
            return true
        } catch {
            errorText = error.localizedDescription
            return false
        }
    }

    private func refreshAfterLearning() async {
        var refreshError: String?
        do {
            rules = try await model.getRules().rules
        } catch {
            refreshError = error.localizedDescription
        }
        if !profileIsDirty {
            do {
                let nextProfile = try await model.getProfileText()
                profileText = nextProfile
                baselineProfile = nextProfile
            } catch {
                refreshError = refreshError ?? error.localizedDescription
            }
        }
        errorText = refreshError
    }

    private func saveProfile() async {
        do {
            let saved = try await model.putProfile(profileText)
            profileText = saved
            baselineProfile = saved
            notice = "画像已保存"
            actionError = nil
        } catch {
            actionError = error.localizedDescription
        }
    }

    private func clearProfile() async {
        do {
            let cleared = try await model.deleteProfile()
            profileText = cleared
            baselineProfile = cleared
            notice = "生成画像已清空，已回退到 config.yaml 的基础兴趣描述。"
            actionError = nil
        } catch {
            actionError = error.localizedDescription
        }
    }

    private func toggle(_ rule: RuleRecord) async {
        do {
            var request = RuleUpdateRequest()
            request.disabled = !rule.disabled
            _ = try await model.updateRule(id: rule.id, request)
            notice = rule.disabled ? "规则已启用" : "规则已停用"
            actionError = nil
            await refreshRules()
        } catch {
            actionError = error.localizedDescription
        }
    }

    private func delete(_ rule: RuleRecord) async {
        do {
            _ = try await model.deleteRule(id: rule.id)
            notice = "已删除"
            actionError = nil
            await refreshRules()
        } catch {
            actionError = error.localizedDescription
        }
    }

    private func replay(_ rule: RuleRecord) async {
        do {
            let response = try await model.replayRules(ruleIDs: [rule.id])
            guard let result = response.results.first else { return }
            if !result.replayable {
                notice = result.warnings.isEmpty ? "该规则无法确定性回放" : result.warnings.joined(separator: "；")
            } else {
                let warningText = result.warnings.isEmpty ? "" : " · " + result.warnings.joined(separator: "；")
                notice = "命中 \(result.hits) 条（负 \(result.hitNegative) / 正 \(result.hitPositive)）· 精确率 \(Self.percent(result.precision)) · 覆盖率 \(Self.percent(result.coverage))\(warningText)"
            }
            actionError = nil
        } catch {
            actionError = error.localizedDescription
        }
    }

    private func assistantDraft() async {
        assistantBusy = true
        defer { assistantBusy = false }
        notice = nil
        actionError = nil
        do {
            assistantResult = try await model.assistantDraft(explanation: assistantText)
            if let result = assistantResult, !result.proposals.isEmpty {
                let refreshed = await refreshRules()
                if refreshed {
                    notice = "已生成 \(result.proposals.count) 条停用草稿，并加入规则列表"
                }
            }
        } catch {
            actionError = "整理失败：\(error.localizedDescription)"
        }
    }

    private static func percent(_ value: Double) -> String {
        "\(Int((value * 100).rounded()))%"
    }
}

private struct AssistantProposalRow: View {
    let rule: RuleRecord

    var body: some View {
        VStack(alignment: .leading, spacing: Spacing.xs) {
            HStack(spacing: Spacing.s) {
                Text(RuleKindText.name(rule.kind))
                    .font(TypographyRole.caption.font)
                    .padding(.horizontal, Spacing.s)
                    .padding(.vertical, Spacing.xs / 2)
                    .background(Capsule().fill(NoticeLevel.info.color.opacity(0.10)))
                Text(rule.title.isEmpty ? rule.pattern : rule.title)
                    .font(TypographyRole.body.font.weight(.medium))
                    .foregroundStyle(DesignColor.text)
                Text("停用草稿")
                    .font(TypographyRole.caption.font)
                    .foregroundStyle(DesignColor.textSecondary)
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
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

private struct RuleRow: View {
    let rule: RuleRecord
    let onToggle: () -> Void
    let onDelete: () -> Void
    let onReplay: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: Spacing.s) {
            HStack(spacing: Spacing.s) {
                Text(RuleKindText.name(rule.kind))
                    .font(TypographyRole.caption.font)
                    .padding(.horizontal, Spacing.s)
                    .padding(.vertical, Spacing.xs / 2)
                    .background(Capsule().fill(NoticeLevel.info.color.opacity(0.10)))
                Text(rule.title.isEmpty ? rule.pattern : rule.title)
                    .font(TypographyRole.body.font.weight(.medium))
                    .foregroundStyle(rule.disabled ? DesignColor.textSecondary : DesignColor.text)
                if rule.disabled {
                    Text("停用中")
                        .font(TypographyRole.caption.font)
                        .foregroundStyle(DesignColor.textSecondary)
                }
                if !rule.source.isEmpty {
                    Text(RuleSourceText.name(rule.source))
                        .font(TypographyRole.caption.font)
                        .foregroundStyle(DesignColor.textSecondary)
                }
                if rule.invalid {
                    Text("正则无效")
                        .font(TypographyRole.caption.font)
                        .foregroundStyle(NoticeLevel.danger.color)
                }
                Spacer()
                HStack(spacing: Spacing.s) {
                    Button(rule.disabled ? "启用" : "停用") { onToggle() }
                    if !rule.disabled && (rule.kind == "drop" || rule.kind == "keep") {
                        Button("回放") { onReplay() }
                    }
                    Button("删除", role: .destructive) { onDelete() }
                }
                .fixedSize()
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
        .padding(.vertical, Spacing.xs)
    }
}
