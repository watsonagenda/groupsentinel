import AppKit
import SwiftUI
import QunshaoEngine
import QunshaoDesign

/// 首次启动向导：白名单 → 目标群/演练 → 模型 → 消息引擎令牌。
/// 校验提示来自纯状态机；保存结果由服务端裁决。
struct SetupWizardView: View {
    @ObservedObject var model: EngineViewModel
    @Binding var draft: SetupWizardDraft
    let configDirectory: String
    let onLater: () -> Void
    let onComplete: (ConfigSaveAck) -> Void

    @State private var isSaving = false
    @State private var errorText: String?
    @State private var savedAck: ConfigSaveAck?
    @State private var confirmation: WizardConfirmation?
    @Environment(\.openURL) private var openURL

    private let officialQQURL = URL(string: "https://im.qq.com/macqq/")!

    private struct WizardConfirmation: Identifiable {
        let id = UUID()
        let message: String
        let request: ConfigPutRequest
    }

    var body: some View {
        VStack(spacing: 0) {
            header
            Divider()
            Form {
                Section {
                    wizardBody
                } header: {
                    Text(stepTitle)
                        .font(TypographyRole.heading.font)
                } footer: {
                    if let message = draft.validationMessage(for: draft.step) {
                        StatusNotice(level: .warning, message: message)
                    } else {
                        Text(stepHint)
                            .font(TypographyRole.caption.font)
                            .foregroundStyle(DesignColor.textSecondary)
                    }
                }

                if let errorText {
                    Section {
                        StatusNotice(level: .danger, message: errorText)
                    }
                }

                if draft.step == .sourceAccessToken {
                    Section {
                        LabeledContent {
                            HStack(spacing: Spacing.s) {
                                Text(model.isQQApplicationInstalled ? "已检测到" : "未检测到")
                                if !model.isQQApplicationInstalled {
                                    Button("打开官方 QQ 下载页") {
                                        openURL(officialQQURL)
                                    }
                                }
                            }
                        } label: {
                            Text("本机 QQ")
                        }
                        LabeledContent {
                            HStack(spacing: Spacing.s) {
                                Text(engineStatusDescription)
                                Button("刷新状态") {
                                    Task {
                                        await model.refreshStatus()
                                        await model.refreshMessageEngineStatus()
                                    }
                                }
                            }
                        } label: {
                            Text("消息引擎")
                        }
                    } header: {
                        Text("安装准备")
                            .font(TypographyRole.heading.font)
                    } footer: {
                        Text("重启后受管 QQ 会启动；首次登录请在 QQ 里扫码，连接状态稍后自动检查。")
                            .font(TypographyRole.caption.font)
                            .foregroundStyle(DesignColor.textSecondary)
                    }
                }

                Section {
                    HStack {
                        if draft.step != .allowGroups {
                            Button("上一步") { previousStep() }
                        }
                        Spacer()
                        Button("稍后配置") { onLater() }
                            .disabled(isSaving)
                        if draft.step == .sourceAccessToken {
                            Button(isSaving ? "正在保存并安装…" : "保存配置") {
                                Task { await save() }
                            }
                                .disabled(isSaving || !draft.isReadyToSave)
                        } else {
                            Button("下一步") { nextStep() }
                                .disabled(!draft.canAdvance(from: draft.step) || isSaving)
                        }
                    }
                } footer: {
                    Text("配置会保存到 config.overrides.yaml，重启引擎后生效。")
                        .font(TypographyRole.caption.font)
                        .foregroundStyle(DesignColor.textSecondary)
                }
            }
            .formStyle(.grouped)
            // 保存面板覆盖后，底层表单仍在视觉树中；同步移出 AX 树并停止命中，
            // 避免读屏或自动化操作到被遮住的控件。
            .accessibilityHidden(savedAck != nil)
            .allowsHitTesting(savedAck == nil)
            .onChange(of: draft.step) { _, newStep in
                guard newStep == .sourceAccessToken else { return }
                Task { await model.refreshMessageEngineStatus() }
            }
            .alert(item: $confirmation) { item in
                Alert(
                    title: Text("这个操作会改变群哨的行为"),
                    message: Text(item.message),
                    primaryButton: .default(Text("确认")) {
                        let confirmed = item.request
                        confirmation = nil
                        Task { await send(confirmed) }
                    },
                    secondaryButton: .cancel { confirmation = nil }
                )
            }
            .overlay {
                if let savedAck {
                    savedPanel(savedAck)
                }
            }
        }
        .frame(width: 620, height: 500)
    }

    private var header: some View {
        VStack(alignment: .leading, spacing: Spacing.s) {
            ProgressView(value: Double(draft.step.rawValue + 1), total: Double(SetupWizardDraft.Step.allCases.count))
            HStack {
                Text("首次启动配置")
                    .font(TypographyRole.title.font)
                    .foregroundStyle(DesignColor.text)
                Spacer()
                Text("第 \(draft.step.rawValue + 1) 屏，共 4 屏")
                    .font(TypographyRole.body.font)
                    .foregroundStyle(DesignColor.textSecondary)
            }
        }
        .padding(.horizontal, Spacing.xxl)
        .padding(.vertical, Spacing.xl)
    }

    // 各步骤保留为独立的 Form 行，行距由 macOS 分组表单原生提供。
    @ViewBuilder
    private var wizardBody: some View {
        switch draft.step {
        case .allowGroups:
            TextField("群号，逗号或换行分隔", text: $draft.allowGroupsText, axis: .vertical)
                .lineLimit(1...4)
            Text("只监控这里列出的群；白名单外的群在任何层级都不会进入系统。")
                .font(TypographyRole.body.font)
                .foregroundStyle(DesignColor.textSecondary)
        case .sinkAndDryRun:
            TextField("只允许转发到这个群", text: $draft.sinkGroup)
            Toggle("先保持演练模式（推荐）", isOn: $draft.dryRun)
            Text("演练模式下判定只记录，不真正发到目标群。确认流程正常后再关闭演练。")
                .font(TypographyRole.body.font)
                .foregroundStyle(DesignColor.textSecondary)
        case .llm:
            LabeledContent("服务类型", value: "OpenAI 兼容")
            TextField("Base URL，例如 http://127.0.0.1:3425/v1", text: $draft.llmBaseURL)
            SecureField("API Key", text: $draft.llmAPIKey)
            TextField("模型名称", text: $draft.llmModel)
            Text("消息正文会发送到你配置的模型服务；如果模型在云端，就会离开本机。")
                .font(TypographyRole.body.font)
                .foregroundStyle(DesignColor.textSecondary)
        case .sourceAccessToken:
            SecureField("消息引擎访问令牌", text: $draft.sourceAccessToken)
            Text("这个令牌必须与消息引擎配置一致，用于群哨接收群消息。")
                .font(TypographyRole.body.font)
                .foregroundStyle(DesignColor.textSecondary)
            if !configDirectory.isEmpty {
                Button("在 Finder 中查看配置文件") { openConfigFile() }
            }
        }
    }

    private var stepTitle: String {
        switch draft.step {
        case .allowGroups: return "第 1 步 · 监控群白名单"
        case .sinkAndDryRun: return "第 2 步 · 唯一目标群与演练"
        case .llm: return "第 3 步 · 模型服务"
        case .sourceAccessToken: return "第 4 步 · 登录 QQ"
        }
    }

    private var stepHint: String {
        switch draft.step {
        case .allowGroups: return "群号是 4–12 位数字。"
        case .sinkAndDryRun: return "目标群也必须是 4–12 位数字。"
        case .llm: return "本机模型可填写 127.0.0.1 地址。"
        case .sourceAccessToken: return "令牌长度为 8–256 个非空白字符。"
        }
    }

    private func save() async {
        await send(draft.buildRequest())
    }

    private func send(_ request: ConfigPutRequest) async {
        isSaving = true
        defer { isSaving = false }
        do {
            let ack = try await model.postConfig(request)
            guard ack.saved else {
                throw MessageEngineCommandError.failed("配置未保存，消息引擎未安装")
            }
            try await model.installMessageEngine()
            errorText = nil
            savedAck = ack
            draft.clearSecrets()
        } catch let error as EngineClientError {
            if case .needsConfirmation(let code, let message) = error {
                confirmation = WizardConfirmation(
                    message: message,
                    request: ConfigEditDraft.addingConfirmation(to: request, for: code)
                )
            } else {
                errorText = error.localizedDescription
            }
        } catch {
            errorText = error.localizedDescription
        }
    }

    private func savedPanel(_ ack: ConfigSaveAck) -> some View {
        ZStack {
            DesignColor.window
            VStack(spacing: Spacing.xl) {
                Image(systemName: "checkmark.circle.fill")
                    .font(TypographyRole.display.font)
                    .foregroundStyle(NoticeLevel.success.color)
                    .accessibilityLabel("配置已保存")
                Text("配置已保存")
                    .font(TypographyRole.title.font)
                    .foregroundStyle(DesignColor.text)
                if !ack.notice.isEmpty {
                    Text(ack.notice)
                        .font(TypographyRole.body.font)
                        .foregroundStyle(DesignColor.textSecondary)
                        .multilineTextAlignment(.center)
                }
                Text("重启后受管 QQ 会启动；首次登录请在 QQ 里扫码，连接状态稍后自动检查。")
                    .font(TypographyRole.body.font)
                    .foregroundStyle(DesignColor.textSecondary)
                    .multilineTextAlignment(.center)
                HStack(spacing: Spacing.m) {
                    Button("稍后手动重启") {
                        onComplete(ack)
                    }
                    .accessibilityIdentifier("setupWizard.restartLater")
                    Button("立即重启") {
                        model.restart()
                        onComplete(ack)
                    }
                    .keyboardShortcut(.defaultAction)
                    .accessibilityIdentifier("setupWizard.restartNow")
                }
            }
            .padding(Spacing.xxl)
            .frame(maxWidth: 440)
        }
    }

    private func nextStep() {
        _ = draft.advance()
    }

    private func previousStep() {
        guard let previous = SetupWizardDraft.Step(rawValue: draft.step.rawValue - 1) else { return }
        draft.step = previous
    }

    private func openConfigFile() {
        var url = URL(fileURLWithPath: configDirectory).appendingPathComponent("config.yaml")
        if !FileManager.default.fileExists(atPath: url.path) {
            url = URL(fileURLWithPath: configDirectory)
        }
        NSWorkspace.shared.activateFileViewerSelecting([url])
    }

    private var engineStatusDescription: String {
        guard let status = model.messageEngineStatus else {
            return "未知"
        }
        if status.installed, let version = status.version, !version.isEmpty {
            return "已安装 \(version)"
        }
        return status.installed ? "已安装" : "未安装"
    }
}
