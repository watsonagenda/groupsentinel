import SwiftUI
import QunshaoEngine
import QunshaoDesign

/// 设置：顶部是引擎状态，下面是监测边界、模型服务、采样参数。
/// 保存只提交变化字段；换目标群 / 关闭演练由服务端要求二次确认。
struct SettingsView: View {
    @ObservedObject var model: EngineViewModel
    @State private var cfg: ConfigSnapshot?
    @State private var draft = ConfigEditDraft()
    @State private var baseline = ConfigEditDraft()
    @State private var hasLLMKey = false
    @State private var notice: String?
    @State private var errorText: String?
    @State private var saveSucceeded = UUID()
    @State private var confirmRequest: ConfirmRequest?
    @State private var restoreRunning = false
    @State private var restoreConfirmVisible = false

    private struct ConfirmRequest: Identifiable {
        let id = UUID()
        let message: String
        let request: ConfigPutRequest
    }

    var body: some View {
        Form {
            Section {
                ContentView(model: model)
            } header: {
                Text("引擎状态")
                    .font(TypographyRole.heading.font)
            }

            Section {
                LabeledContent("安装状态") {
                    Text(messageEngineStatusDescription)
                        .foregroundStyle(DesignColor.textSecondary)
                }
                HStack {
                    Button("还原 QQ", role: .destructive) {
                        restoreConfirmVisible = true
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(DesignColor.danger)
                    .disabled(restoreRunning)
                    if restoreRunning {
                        ProgressView()
                            .controlSize(.small)
                        Text("正在还原 QQ…")
                            .font(TypographyRole.caption.font)
                            .foregroundStyle(DesignColor.textSecondary)
                    }
                }
            } header: {
                Text("消息引擎")
                    .font(TypographyRole.heading.font)
            } footer: {
                Text("还原 QQ 会恢复 QQ 自身启动方式，并删除群哨消息引擎文件。群哨消息引擎将停止收发消息。")
                    .font(TypographyRole.caption.font)
                    .foregroundStyle(DesignColor.textSecondary)
            }

            Section {
                LabeledContent("监控群（白名单）") {
                    TextField(
                        "",
                        text: $draft.allowGroupsText,
                        prompt: Text("群号，逗号或换行分隔").font(TypographyRole.caption.font),
                        axis: .vertical
                    )
                        .lineLimit(1...4)
                        .frame(minWidth: 240)
                }
                LabeledContent("唯一目标群号") {
                    TextField(
                        "",
                        text: $draft.sinkGroup,
                        prompt: Text("只允许转发到这个群").font(TypographyRole.caption.font)
                    )
                        .frame(width: 160)
                }
                Toggle("演练模式（dry_run）：判定只记录，不真正发到目标群", isOn: $draft.dryRun)
            } header: {
                Text("定向监测")
                    .font(TypographyRole.heading.font)
            } footer: {
                Text("只监控白名单群，外发只允许到唯一目标群。默认保持演练。")
                    .font(TypographyRole.caption.font)
                    .foregroundStyle(DesignColor.textSecondary)
            }

            Section {
                Picker("模型服务", selection: $draft.llmProvider) {
                    Text("关闭").tag("off")
                    Text("OpenAI 兼容").tag("openai_compatible")
                }
                LabeledContent("Base URL") {
                    TextField("", text: $draft.llmBaseURL, prompt: Text("例如 http://127.0.0.1:3425/v1"))
                        .disabled(draft.llmProvider == "off")
                }
                LabeledContent("模型名称") {
                    TextField("", text: $draft.llmModel, prompt: Text("例如 group/qunshao-judge"))
                        .disabled(draft.llmProvider == "off")
                }
                LabeledContent("API Key") {
                    SecureField(
                        hasLLMKey ? "已保存，留空不修改" : "输入 API Key",
                        text: $draft.llmAPIKey
                    )
                    .disabled(draft.llmProvider == "off")
                }
                LabeledContent("当前状态") {
                    Text(hasLLMKey ? "API Key 已配置" : "API Key 未配置")
                        .foregroundStyle(DesignColor.textSecondary)
                }
            } header: {
                Text("模型服务")
                    .font(TypographyRole.heading.font)
            } footer: {
                Text("消息正文会发送到你配置的模型服务；如果服务在云端，消息会离开本机。密钥不回显，留空不会覆盖已有密钥。")
                    .font(TypographyRole.caption.font)
                    .foregroundStyle(DesignColor.textSecondary)
            }

            Section {
                Stepper(value: $draft.minConfirmed, in: 1...1000) {
                    LabeledContent("进入分析所需最少确认数") {
                        Text("\(draft.minConfirmed)")
                            .monospacedDigit()
                    }
                }
                Stepper(value: $draft.targetCount, in: 1...5000) {
                    LabeledContent("采样目标条数") {
                        Text("\(draft.targetCount)")
                            .monospacedDigit()
                    }
                }
                Stepper(value: $draft.targetHours, in: 1...8760) {
                    LabeledContent("采样时长（小时）") {
                        Text("\(draft.targetHours)")
                            .monospacedDigit()
                    }
                }
            } header: {
                Text("采样与学习参数")
                    .font(TypographyRole.heading.font)
            }

            Section {
                HStack {
                    Button {
                        Task { await save() }
                    } label: {
                        HStack {
                            Text("保存设置")
                            Image(systemName: "checkmark.circle.fill")
                                .symbolEffect(.bounce, value: saveSucceeded)
                        }
                    }
                    .disabled(cfg == nil)
                    Spacer()
                    if let cfg {
                        Text("面板 \(cfg.webUIHost):\(cfg.webUIPort) ｜ 模型 \(cfg.llm.provider)")
                            .font(TypographyRole.caption.font)
                            .foregroundStyle(DesignColor.textSecondary)
                    }
                }
            } footer: {
                Text("配置保存到 config.overrides.yaml，重启引擎后生效。")
                    .font(TypographyRole.caption.font)
                    .foregroundStyle(DesignColor.textSecondary)
            }
        }
        .formStyle(.grouped)
        .safeAreaInset(edge: .bottom, spacing: Spacing.s) {
            VStack(spacing: Spacing.s) {
                if let notice {
                    StatusNotice(level: .success, message: notice)
                        .transition(.move(edge: .bottom).combined(with: .opacity))
                }
                if let errorText {
                    StatusNotice(level: .danger, message: errorText, actionTitle: "知道了") {
                        self.errorText = nil
                    }
                    .transition(.move(edge: .bottom).combined(with: .opacity))
                }
            }
            .padding(.horizontal, Spacing.l)
            .padding(.vertical, Spacing.m)
            .animation(Motion.standard, value: notice)
            .animation(Motion.standard, value: errorText)
        }
        .task {
            await load(force: true)
            await model.refreshMessageEngineStatus()
        }
        .onReceive(NotificationCenter.default.publisher(for: .qunshaoEngineReady)) { _ in
            Task {
                await load()
                await model.refreshMessageEngineStatus()
            }
        }
        .alert(item: $confirmRequest) { request in
            Alert(
                title: Text("这个操作会改变群哨的行为"),
                message: Text(request.message),
                primaryButton: .default(Text("确认")) {
                    let confirmed = request.request
                    confirmRequest = nil
                    Task { await send(confirmed) }
                },
                secondaryButton: .cancel { confirmRequest = nil }
            )
        }
        .confirmationDialog(
            "确定要还原 QQ 吗？",
            isPresented: $restoreConfirmVisible,
            titleVisibility: .visible
        ) {
            Button("还原 QQ", role: .destructive) {
                Task { await restoreQQ() }
            }
            Button("取消", role: .cancel) {}
        } message: {
            Text("群哨消息引擎文件会被删除，受管 QQ 会被停止；消息将停止收发。")
        }
        .navigationTitle("设置")
    }

    private func load(force: Bool = false) async {
        do {
            let config = try await model.getConfig()
            if force || draft == baseline {
                apply(config)
            } else {
                cfg = config
                hasLLMKey = config.llm.hasKey
            }
            errorText = nil
        } catch {
            errorText = error.localizedDescription
        }
    }

    private func apply(_ config: ConfigSnapshot) {
        cfg = config
        let loaded = ConfigEditDraft(config: config)
        draft = loaded
        baseline = loaded
        hasLLMKey = config.llm.hasKey
    }

    private func save() async {
        guard let config = cfg else {
            errorText = "配置还没读取完成，请稍后重试。"
            return
        }
        await send(draft.buildRequest(against: config))
    }

    private func send(_ request: ConfigPutRequest) async {
        do {
            let ack = try await model.postConfig(request)
            if let updated = ack.config {
                apply(updated)
            } else {
                await load(force: true)
            }
            notice = [ack.notice, "已保存到 config.overrides.yaml，重启 qunshao 后生效。"]
                .filter { !$0.isEmpty }
                .joined(separator: "\n")
            errorText = nil
            saveSucceeded = UUID()
        } catch let error as EngineClientError {
            if case .needsConfirmation(let code, let message) = error {
                confirmRequest = ConfirmRequest(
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

    private var messageEngineStatusDescription: String {
        guard let status = model.messageEngineStatus else {
            return "状态未知"
        }
        if status.installed, let version = status.version, !version.isEmpty {
            return "已安装 \(version)"
        }
        return status.installed ? "已安装" : "未安装"
    }

    private func restoreQQ() async {
        restoreRunning = true
        notice = nil
        errorText = nil
        do {
            try await model.restoreQQ()
            await model.refreshMessageEngineStatus()
            notice = "QQ 入口已还原，消息引擎文件已删除，受管 QQ 已停止。"
        } catch {
            errorText = error.localizedDescription
        }
        restoreRunning = false
    }
}
