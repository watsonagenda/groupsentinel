import SwiftUI
import QunshaoEngine
import QunshaoDesign

/// 设置（第 3 步）：监控群、唯一目标群、演练开关、采样参数、画像。
/// 保存写入 config.overrides.yaml，重启后生效（与网页面板一致）。
/// 二次确认由服务端裁决：换目标群 / 关闭演练分别带对应确认位，
/// 服务端会返回结构化 code，UI 据此弹对应确认，不自己判断该不该放行。
struct SettingsView: View {
    @ObservedObject var model: EngineViewModel
    @State private var cfg: ConfigSnapshot?
    @State private var sinkGroup = ""
    @State private var allowGroupsText = ""
    @State private var dryRun = true
    @State private var minConfirmed = 30
    @State private var targetCount = 400
    @State private var targetHours = 168
    @State private var profileText = ""
    @State private var savedProfile: String?
    @State private var notice: String?
    @State private var errorText: String?
    @State private var saveSucceeded = UUID()
    @State private var confirmRequest: ConfirmRequest?
    @State private var confirmClearProfile = false

    private struct ConfirmRequest: Identifiable {
        let id = UUID()
        let code: ServerErrorCode
        let message: String
        let action: WriteAction
    }

    /// 确认后再跑的动作：把对应确认位带上，原样重试同一个保存。
    private enum WriteAction: Identifiable {
        case saveSink(String)
        case saveDryRun(Bool)

        var id: String {
            switch self {
            case .saveSink: return "save-sink"
            case .saveDryRun(let v): return "save-dryrun-\(v)"
            }
        }
    }

    var body: some View {
        Form {
            Section {
                LabeledContent("监控群（白名单）") {
                    TextField(
                        "",
                        text: $allowGroupsText,
                        prompt: Text("群号，逗号或换行分隔").font(TypographyRole.caption.font),
                        axis: .vertical
                    )
                        .lineLimit(1...4)
                        .frame(minWidth: 240)
                }
                LabeledContent("唯一目标群号") {
                    TextField(
                        "",
                        text: $sinkGroup,
                        prompt: Text("只允许转发到这个群").font(TypographyRole.caption.font)
                    )
                        .frame(width: 160)
                }
                Toggle("演练模式（dry_run）：判定只记录，不真正发到目标群", isOn: $dryRun)
            } header: {
                Text("定向监测：只监控上面列出的群，只转发到唯一一个目标群。")
                    .font(TypographyRole.heading.font)
            }

            Section {
                LabeledContent("进入分析所需最少确认数") {
                    Stepper("\(minConfirmed)", value: $minConfirmed, in: 1...1000)
                }
                LabeledContent("采样目标条数") {
                    Stepper("\(targetCount)", value: $targetCount, in: 1...5000)
                }
                LabeledContent("采样时长（小时）") {
                    Stepper("\(targetHours)", value: $targetHours, in: 1...8760)
                }
            } header: {
                Text("采样训练")
                    .font(TypographyRole.heading.font)
            }

            Section {
                if let savedProfile {
                    Text(savedProfile.isEmpty ? "生成画像已清空（当前使用 config.yaml 的基础兴趣描述）"
                                             : "当前画像：\(savedProfile.prefix(60))…")
                        .font(TypographyRole.caption.font)
                        .foregroundStyle(DesignColor.textSecondary)
                }
                TextEditor(text: $profileText)
                    .font(TypographyRole.body.font)
                    .frame(minHeight: 96)
                HStack {
                    Button("保存画像") { Task { await saveProfile() } }
                    Button("清空生成画像", role: .destructive) { confirmClearProfile = true }
                        .buttonStyle(.borderedProminent)
                        .tint(DesignColor.danger)
                }
            } header: {
                Text("个人画像")
                    .font(TypographyRole.heading.font)
            } footer: {
                Text("画像会随每次判定发送给你配置的模型服务（如果模型在云端，就会离开本机）。清空后回退到 config.yaml 的基础兴趣描述。")
                    .font(TypographyRole.caption.font)
                    .foregroundStyle(DesignColor.textSecondary)
            }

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
                Spacer()
                Button("返回看板") {
                    NotificationCenter.default.post(
                        name: .qunshaoSelectSidebar,
                        object: nil,
                        userInfo: ["sidebar": AppSidebar.board.rawValue]
                    )
                }
                if let cfg {
                    Text("面板 \(cfg.webUIHost):\(cfg.webUIPort) ｜ 模型 \(cfg.llm.provider)")
                        .font(TypographyRole.caption.font)
                        .foregroundStyle(DesignColor.textSecondary)
                }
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
        .task { await load() }
        .onReceive(NotificationCenter.default.publisher(for: .qunshaoEngineReady)) { _ in
            Task { await load() }
        }
        .alert(item: $confirmRequest) { req in
            Alert(
                title: Text("这个操作会改变群哨的行为"),
                message: Text(req.message),
                primaryButton: .cancel { confirmRequest = nil },
                secondaryButton: .destructive(Text("确认")) { Task { await runConfirmed(req.action) } }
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
        .navigationTitle("设置")
    }

    private func load() async {
        do {
            let c = try await model.getConfig()
            cfg = c
            sinkGroup = c.sinkGroup
            dryRun = c.dryRun
            allowGroupsText = c.allowGroups.joined(separator: ", ")
            minConfirmed = c.train.minConfirmed
            targetCount = c.train.targetCount
            targetHours = c.train.targetHours
            if let p = try? await model.getProfileText() { savedProfile = p }
        } catch {
            errorText = error.localizedDescription
        }
    }

    /// 组装只提交变更字段的请求。
    private func buildRequest(confirmSink: Bool = false, confirmDryRun: Bool = false) -> ConfigPutRequest {
        var r = ConfigPutRequest()
        if cfg?.sinkGroup ?? "" != sinkGroup { r.sinkGroup = sinkGroup }
        if cfg?.dryRun ?? true != dryRun { r.dryRun = dryRun }
        if allowGroupsText != (cfg?.allowGroups.joined(separator: ", ") ?? "") {
            r.allowGroups = parseGroups(allowGroupsText)
        }
        if minConfirmed != cfg?.train.minConfirmed { r.trainMinConfirmed = minConfirmed }
        if targetCount != cfg?.train.targetCount { r.trainTargetCount = targetCount }
        if targetHours != cfg?.train.targetHours { r.trainTargetHours = targetHours }
        if confirmSink { r.confirmSinkChange = true }
        if confirmDryRun { r.confirmDisableDryRun = true }
        return r
    }

    /// 网页面板用同样的宽松分隔（逗号/空白）。
    private func parseGroups(_ text: String) -> [String] {
        text.split { ",， \n\t".contains($0) }
            .map { String($0).trimmingCharacters(in: .whitespaces) }
            .filter { !$0.isEmpty }
    }

    private func save() async {
        do {
            let ack = try await model.postConfig(buildRequest())
            cfg = ack.config
            notice = [ack.notice, "已保存到 config.overrides.yaml，重启 qunshao 后生效。"]
                .filter { !$0.isEmpty }
                .joined(separator: "\n")
            saveSucceeded = UUID()
            errorText = nil
        } catch let e as EngineClientError {
            if case .needsConfirmation(let code, let message) = e {
                confirmRequest = ConfirmRequest(
                    code: code,
                    message: message,
                    action: code == .confirmSinkChange ? .saveSink(sinkGroup) : .saveDryRun(dryRun))
            } else {
                errorText = e.localizedDescription
            }
        } catch {
            errorText = error.localizedDescription
        }
    }

    private func saveProfile() async {
        do {
            savedProfile = try await model.putProfile(profileText)
            notice = "画像已保存"
            errorText = nil
        } catch {
            errorText = error.localizedDescription
        }
    }

    private func clearProfile() async {
        do {
            savedProfile = try await model.deleteProfile()
            profileText = ""
            notice = "生成画像已清空，回退到 config.yaml 的基础兴趣描述。"
            errorText = nil
        } catch {
            errorText = error.localizedDescription
        }
    }

    /// 确认后原样重试同一个保存动作，带上对应确认位。
    private func runConfirmed(_ action: WriteAction) async {
        do {
            switch action {
            case .saveSink:
                _ = try await model.postConfig(buildRequest(confirmSink: true))
            case .saveDryRun:
                _ = try await model.postConfig(buildRequest(confirmDryRun: true))
            }
            notice = "已保存到 config.overrides.yaml，重启 qunshao 后生效。"
            errorText = nil
            await load()
        } catch {
            errorText = error.localizedDescription
        }
    }
}
