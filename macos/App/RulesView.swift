import SwiftUI
import QunshaoEngine
import QunshaoDesign

/// 机制（第 4 步）：规则库、回放、新建规则、规则助理。
/// 提案只保存为停用草稿；启用 / 停用 / 删除都由服务端执行。
struct RulesView: View {
    @ObservedObject var model: EngineViewModel

    @State private var rules: [RuleRecord] = []
    @State private var loading = false
    @State private var errorText: String?
    @State private var actionError: String?
    @State private var notice: String?
    @State private var ruleToDelete: RuleRecord?
    @State private var dataLoaded = false

    // 新建
    @State private var newKind = "hint"
    @State private var newTitle = ""
    @State private var newDescription = ""
    @State private var newCondition = ""
    @State private var newException = ""
    @State private var newPattern = ""

    // 助理
    @State private var assistantText = ""
    @State private var assistantBusy = false
    @State private var assistantResult: AssistantDraftResponse?

    private var failure: LoadFailurePresentation {
        LoadFailurePresentation(hasData: dataLoaded, message: errorText)
    }

    private var canCreate: Bool {
        switch newKind {
        case "drop", "keep": return !newPattern.trimmingCharacters(in: .whitespaces).isEmpty
        case "hint": return !newTitle.isEmpty || !newDescription.isEmpty || !newCondition.isEmpty
        default: return false
        }
    }

    var body: some View {
        VStack(spacing: 0) {
            if dataLoaded {
                if let message = failure.inlineMessage {
                    RefreshErrorBanner(message: message) { Task { await load() } }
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
                        libraryPanel
                        createPanel
                        assistantPanel
                    }
                    .padding(Spacing.l)
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
            } else if let message = failure.blockingMessage {
                errorState(message)
            } else {
                ProgressView("正在读取规则库…")
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .navigationTitle("机制")
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                Button {
                    Task { await load() }
                } label: {
                    Image(systemName: "arrow.clockwise")
                }
                .help("刷新机制")
                .accessibilityLabel("刷新机制")
                .disabled(loading)
            }
        }
        .task { await load() }
        .onReceive(NotificationCenter.default.publisher(for: .qunshaoEngineReady)) { _ in
            Task { await load() }
        }
        .alert(item: $ruleToDelete) { rule in
            Alert(
                title: Text("删除这条规则？"),
                message: Text("\(rule.title.isEmpty ? rule.pattern : rule.title)\n删除后立即失效。"),
                primaryButton: .destructive(Text("删除")) { Task { await delete(rule) } },
                secondaryButton: .cancel(Text("取消")))
        }
    }

    private var libraryPanel: some View {
        DesignCard {
            VStack(alignment: .leading, spacing: Spacing.m) {
                Text("规则库（\(rules.count)）")
                    .font(TypographyRole.heading.font.monospacedDigit())
                    .foregroundStyle(DesignColor.text)
                Text("drop 命中直接忽略、keep 命中直接送模型；hint 是自然语言提示，由模型解释执行。")
                    .font(TypographyRole.caption.font)
                    .foregroundStyle(DesignColor.textSecondary)
                if rules.isEmpty {
                    Text("还没有规则。用下面的表单新建，或让助理把你的判断整理成规则。")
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

    private var createPanel: some View {
        DesignCard {
            VStack(alignment: .leading, spacing: Spacing.m) {
                Text("新建规则")
                    .font(TypographyRole.heading.font)
                    .foregroundStyle(DesignColor.text)
                Picker("类型", selection: $newKind) {
                    Text("提示（自然语言条件规则，优先用这种）").tag("hint")
                    Text("丢弃（正则命中直接忽略）").tag("drop")
                    Text("关注（正则命中直接送模型）").tag("keep")
                }
                .pickerStyle(.radioGroup)
                TextField("标题，例如「秒杀里的好东西」", text: $newTitle)
                TextField("规则描述", text: $newDescription)
                TextField("触发条件，例如：出现「限量」「秒杀」", text: $newCondition)
                TextField("例外情况，例如：纯广告刷屏除外", text: $newException)
                if newKind == "drop" || newKind == "keep" {
                    TextField("Go 正则，例如：限量|秒杀", text: $newPattern)
                }
                HStack {
                    Button("创建并启用") { Task { await create() } }
                        .disabled(loading || !canCreate)
                    Spacer()
                }
            }
        }
    }

    private var assistantPanel: some View {
        DesignCard {
            VStack(alignment: .leading, spacing: Spacing.m) {
                Text("规则助理")
                    .font(TypographyRole.heading.font)
                    .foregroundStyle(DesignColor.text)
                Text("把说不清的情况写成自然语言，模型整理成规则提案（只保存为停用草稿，不会自动生效）。")
                    .font(TypographyRole.caption.font)
                    .foregroundStyle(DesignColor.textSecondary)
                TextEditor(text: $assistantText)
                    .font(TypographyRole.body.font)
                    .frame(minHeight: 90)
                    .overlay(alignment: .topLeading) {
                        if assistantText.isEmpty {
                            Text("把复杂的情况讲清楚。例如：\n「淘宝客的群我基本不看，但里面出现『内部价』『返利』并带链接时，我会看一眼是不是自己要买的东西；纯口令和盖楼直接忽略。」")
                                .font(TypographyRole.body.font)
                                .foregroundStyle(DesignColor.textTertiary)
                                .padding(Spacing.s)
                                .allowsHitTesting(false)
                        }
                    }
                HStack {
                    Button("整理成规则") { Task { await assistantDraft() } }
                        .disabled(assistantBusy || assistantText.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                    if assistantBusy {
                        HStack(spacing: Spacing.s) {
                            ProgressView()
                                .controlSize(.small)
                            Text("模型整理中，最长可能需要 2 分钟…")
                                .font(TypographyRole.caption.font)
                                .foregroundStyle(DesignColor.textSecondary)
                        }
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
                        RuleDraftRow(rule: proposal, isSelected: false, selectionDisabled: true, onToggle: {})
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
            title: "机制没能取到数据",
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
            rules = try await model.getRules().rules
            dataLoaded = true
            errorText = nil
        } catch {
            errorText = error.localizedDescription
        }
    }

    private func toggle(_ rule: RuleRecord) async {
        do {
            var req = RuleUpdateRequest()
            req.disabled = !rule.disabled
            _ = try await model.updateRule(id: rule.id, req)
            notice = rule.disabled ? "规则已启用" : "规则已停用"
            actionError = nil
            await load()
        } catch { actionError = error.localizedDescription }
    }

    private func delete(_ rule: RuleRecord) async {
        do {
            _ = try await model.deleteRule(id: rule.id)
            notice = "已删除"
            actionError = nil
            await load()
        } catch { actionError = error.localizedDescription }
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
        } catch { actionError = error.localizedDescription }
    }

    private func create() async {
        do {
            let req = RuleCreateRequest(
                kind: newKind,
                title: newTitle,
                description: newDescription,
                condition: newCondition,
                exception: newException,
                pattern: newPattern)
            _ = try await model.createRule(req)
            notice = "规则已创建并启用"
            newTitle = ""
            newDescription = ""
            newCondition = ""
            newException = ""
            newPattern = ""
            actionError = nil
            await load()
        } catch { actionError = error.localizedDescription }
    }

    private func assistantDraft() async {
        assistantBusy = true
        defer { assistantBusy = false }
        do {
            assistantResult = try await model.assistantDraft(explanation: assistantText)
            actionError = nil
        } catch { actionError = error.localizedDescription }
    }

    private static func percent(_ value: Double) -> String {
        "\(Int((value * 100).rounded()))%"
    }
}

private struct RuleRow: View {
    let rule: RuleRecord
    let onToggle: () -> Void
    let onDelete: () -> Void
    let onReplay: () -> Void
    @State private var hovered = false

    var body: some View {
        DesignCard(isHovered: hovered) {
            VStack(alignment: .leading, spacing: Spacing.s) {
                HStack(spacing: Spacing.s) {
                    Text(RuleKindText.name(rule.kind))
                        .font(TypographyRole.caption.font)
                        .padding(.horizontal, Spacing.s)
                        .padding(.vertical, 1)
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
                    .opacity(hovered ? 1 : 0)
                    .allowsHitTesting(hovered)
                    .animation(Motion.standard, value: hovered)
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
        .contentShape(Rectangle())
        .onHover { hovered = $0 }
    }
}
