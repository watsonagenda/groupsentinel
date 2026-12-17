import AppKit
import SwiftUI
import QunshaoEngine
import QunshaoDesign

// 第 1 步：Swift 骨架 + 进程管理。
// 只显示引擎在线/版本；关窗、⌘Q、Dock 右键退出共用一份 SIGTERM→同步等待。

@main
struct QunshaoApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) private var appDelegate
    @StateObject private var model = EngineViewModel()
    @State private var activeSidebar: AppSidebar? = .board
    @State private var wizardDraft = SetupWizardDraft()
    @State private var wizardVisible = false
    @State private var wizardDeferred = false

    var body: some Scene {
        WindowGroup("群哨（预览）") {
            NavigationSplitView {
                List(selection: $activeSidebar) {
                    Section {
                        ForEach(AppSidebar.monitorGroup) { item in
                            sidebarRow(item)
                        }
                    } header: {
                        sidebarHeader("监控")
                    }
                    Section {
                        ForEach(AppSidebar.tuningGroup) { item in
                            sidebarRow(item)
                        }
                    } header: {
                        sidebarHeader("调优")
                    }
                    Section {
                        ForEach(AppSidebar.systemGroup) { item in
                            sidebarRow(item)
                        }
                    } header: {
                        sidebarHeader("系统")
                    }
                }
                .listStyle(.sidebar)
                .scrollContentBackground(.hidden)
                .glassSidebar()
                .navigationSplitViewColumnWidth(
                    min: LayoutMetrics.sidebarMinWidth,
                    ideal: LayoutMetrics.sidebarIdealWidth
                )
            } detail: {
                VStack(spacing: 0) {
                    // 横幅放在详情列内，不能覆盖侧边栏或页面工具条。
                    if let guidance = model.setupGuidance, !guidance.isComplete {
                        SetupGuidanceBanner(
                            guidance: guidance,
                            configDirectory: model.configDirectory,
                            onFillWizard: {
                                wizardDeferred = true
                                if let draft = model.makeSetupWizardDraft() {
                                    wizardDraft = draft
                                    wizardDraft.resume()
                                    wizardVisible = true
                                }
                            },
                            onOpenConfig: openConfigDirectory
                        )
                        Divider()
                    }
                    sidebarContent
                }
                .background(DesignColor.window)
                .toolbarBackground(.visible, for: .windowToolbar)
                .frame(minWidth: LayoutMetrics.detailMinWidth)
            }
            .navigationSplitViewStyle(.balanced)
            .sheet(isPresented: $wizardVisible) {
                SetupWizardView(
                    model: model,
                    draft: $wizardDraft,
                    configDirectory: model.configDirectory,
                    onLater: {
                        wizardDraft.deferUntilLater()
                        wizardVisible = false
                        wizardDeferred = true
                    },
                    onComplete: { _ in
                        wizardVisible = false
                    }
                )
            }
            .animation(Motion.standard, value: activeSidebar)
            .frame(minWidth: 840, minHeight: 480)
            .onAppear { model.startIfNeeded() }
            .task {
                while !Task.isCancelled {
                    try? await Task.sleep(for: .seconds(15))
                    guard !Task.isCancelled else { break }
                    await model.refreshStatus()
                }
            }
            .onReceive(NotificationCenter.default.publisher(for: .qunshaoSelectSidebar)) { note in
                if let raw = note.userInfo?["sidebar"] as? String,
                   let item = AppSidebar(rawValue: raw) {
                    activeSidebar = item
                }
            }
            .onChange(of: model.setupGuidance) { _, guidance in
                guard let guidance, !guidance.isComplete, !wizardDeferred, !wizardVisible else { return }
                guard let draft = model.makeSetupWizardDraft() else { return }
                wizardDraft = draft
                wizardVisible = true
            }
        }
        .defaultSize(width: 920, height: 560)
        .windowStyle(.titleBar)
        .windowToolbarStyle(.unified)
    }

    private func sidebarRow(_ item: AppSidebar) -> some View {
        NavigationLink(value: item) {
            if item == .deferred {
                HStack {
                    Label(item.title, systemImage: item.image)
                    if let pending = model.pending, pending > 0 {
                        Spacer(minLength: Spacing.s)
                        Text("\(pending)")
                            .font(TypographyRole.caption.font.monospacedDigit())
                            .foregroundStyle(DesignColor.text)
                            .padding(.horizontal, Spacing.s)
                            .padding(.vertical, Spacing.xs / 2)
                            .background(Capsule().fill(NoticeLevel.warning.color.opacity(0.15)))
                            .accessibilityLabel("\(pending) 条待定")
                    }
                }
            } else {
                Label(item.title, systemImage: item.image)
            }
        }
    }

    private func sidebarHeader(_ text: String) -> some View {
        Text(text)
            .font(TypographyRole.caption.font)
            .foregroundStyle(DesignColor.textSecondary)
    }

    @ViewBuilder
    private var sidebarContent: some View {
        switch activeSidebar {
        case .board:
            BoardView(model: model)
        case .deferred:
            DeferredView(model: model)
        case .digest:
            DigestView(model: model)
        case .training:
            TrainingView(model: model)
        case .analysis:
            AnalysisView(model: model)
        case .rules:
            RulesView(model: model)
        case .assistant:
            AssistantView(model: model)
        case .settings:
            SettingsView(model: model)
        case .engine:
            ContentView(model: model)
        case nil:
            BoardView(model: model)
        }
    }

    private func openConfigDirectory(_ directory: String) {
        guard !directory.isEmpty else { return }
        var url = URL(fileURLWithPath: directory).appendingPathComponent("config.yaml")
        if !FileManager.default.fileExists(atPath: url.path) {
            url = URL(fileURLWithPath: directory)
        }
        NSWorkspace.shared.activateFileViewerSelecting([url])
    }
}

enum AppSidebar: String, CaseIterable, Identifiable, Hashable {
    case board, deferred, digest, training, analysis, rules, assistant, settings, engine

    /// 侧边栏三段：看的 / 调的 / 系统的。让九项有扫描顺序，而不是一列平铺。
    static let monitorGroup: [AppSidebar] = [.board, .deferred, .digest]
    static let tuningGroup: [AppSidebar] = [.training, .analysis, .rules, .assistant]
    static let systemGroup: [AppSidebar] = [.settings, .engine]

    var id: String { rawValue }

    var title: String {
        switch self {
        case .board: return "看板"
        case .deferred: return "待定"
        case .digest: return "日报"
        case .training: return "训练"
        case .analysis: return "分析"
        case .rules: return "机制"
        case .assistant: return "助理"
        case .settings: return "设置"
        case .engine: return "引擎"
        }
    }

    var image: String {
        switch self {
        case .board: return "rectangle.split.3x1"
        case .deferred: return "tray.full"
        case .digest: return "doc.text"
        case .training: return "graduationcap"
        case .analysis: return "wand.and.stars"
        case .rules: return "text.badge.checkmark"
        case .assistant: return "bubble.left.and.text.bubble.right"
        case .settings: return "gearshape"
        case .engine: return "cpu"
        }
    }
}

extension Notification.Name {
    static let qunshaoSelectSidebar = Notification.Name("QunshaoSelectSidebar")
}

/// 「去填写」→ 打开向导。这里保留扩展位置，避免其它页面继续引用旧通知名。
extension SetupGuidanceBanner {
    static let selectSettingsNotification = Notification.Name("QunshaoSelectSidebar")
}

/// 未填齐必填配置时常驻；填齐后由 ViewModel 重新读取 status 自动消失。
private struct SetupGuidanceBanner: View {
    let guidance: SetupGuidance
    let configDirectory: String
    let onFillWizard: () -> Void
    let onOpenConfig: (String) -> Void

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: Spacing.m) {
            Image(systemName: "exclamationmark.triangle.fill")
                .foregroundStyle(NoticeLevel.warning.color)
                .accessibilityLabel("配置未完成")
            VStack(alignment: .leading, spacing: Spacing.xs) {
                Text(guidance.title)
                    .font(TypographyRole.heading.font)
                    .foregroundStyle(DesignColor.text)
                Text(guidance.detail)
                    .font(TypographyRole.caption.font)
                    .foregroundStyle(DesignColor.textSecondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .textSelection(.enabled)
            }
            Spacer(minLength: Spacing.s)
            Button("打开配置", action: { onOpenConfig(configDirectory) })
                .controlSize(.small)
                .disabled(configDirectory.isEmpty)
                .accessibilityLabel("在 Finder 中打开配置文件")
            Button("去填写", action: onFillWizard)
                .controlSize(.small)
        }
        // 注意：不要用 accessibilityElement(children: .combine) 把横幅合成一个元素，
        // 那样两个按钮就不再是独立可点控件，真实用户也用不了。
        .accessibilityElement(children: .contain)
        .padding(.horizontal, Spacing.l)
        .padding(.vertical, Spacing.m)
        .background(NoticeLevel.warning.color.opacity(0.10))
    }
}

final class AppDelegate: NSObject, NSApplicationDelegate {
    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool {
        true
    }

    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        // ⌘Q / Dock「退出」/ 最后一个窗口关闭都会合流到这里。
        EngineRuntime.shared.shutdownBlocking()
        return .terminateNow
    }
}

/// 全局单例只持有「停止」这一个副作用，保证三条退出路径共用同一份实现。
@MainActor
final class EngineRuntime {
    static let shared = EngineRuntime()
    private var process: EngineProcess?
    private let lock = NSLock()

    func register(_ process: EngineProcess) {
        lock.lock(); self.process = process; lock.unlock()
    }

    /// 同步等待引擎收尾：SIGTERM → 最多 10 秒 → SIGKILL。返回是否体面退出。
    @discardableResult
    func shutdownBlocking() -> Bool {
        lock.lock()
        let p = process
        process = nil
        lock.unlock()
        guard let p else { return true }
        return p.stop(gracePeriod: EngineProcess.defaultGracePeriod)
    }
}

@MainActor
final class EngineViewModel: ObservableObject {
    @Published private(set) var state: EngineState = .idle
    @Published private(set) var lastError: String?
    @Published private(set) var engineVersion: String = ""
    @Published private(set) var connected: Bool = false
    @Published private(set) var pending: Int?
    @Published private(set) var dryRun: Bool = true
    @Published private(set) var setupGuidance: SetupGuidance?
    private var latestStatus: StatusResponse?
    /// 引擎配置所在目录。握手时就记下，引擎退出后仍可用（查日志/重启都要用）。
    @Published private(set) var configDirectory: String = ""
    private var client: EngineClient?
    private var started = false

    func startIfNeeded() {
        guard !started else { return }
        started = true
        start()
    }

    func restart() {
        _ = EngineRuntime.shared.shutdownBlocking()
        started = false
        startIfNeeded()
    }

    private func start() {
        state = .starting
        lastError = nil
        guard let binary = EngineDiscovery.locate() else {
            state = .failed("找不到 qunshao-engine（应随 .app 打包在 Contents/Resources）")
            return
        }
        // 开发期由启动脚本注入配置目录；打包后与引擎同目录的配置。
        let cwd = ProcessInfo.processInfo.environment["QUNSHAO_CONFIG_DIR"]
            .map { URL(fileURLWithPath: ($0 as NSString).expandingTildeInPath) }
            ?? FileManager.default.homeDirectoryForCurrentUser.appendingPathComponent("qunshao")
        try? FileManager.default.createDirectory(at: cwd, withIntermediateDirectories: true)

        let process = EngineProcess(
            binaryURL: binary,
            workingDirectory: cwd,
            stderrLogURL: cwd.appendingPathComponent("app-console.log")
        )
        EngineRuntime.shared.register(process)
        do {
            try process.start(onHandshake: { [weak self] handshake in
                Task { @MainActor in
                    guard let self else { return }
                    guard handshake.isSupported else {
                        self.state = .failed("引擎握手版本不兼容（\(handshake.api)）")
                        return
                    }
                    self.client = try? EngineClient.from(handshake: handshake)
                    self.configDirectory = (handshake.configPath as NSString).deletingLastPathComponent
                    self.state = .running(handshake)
                    // 各视图的首次加载可能跑在 client 就绪之前（那时请求发不出去），
                    // 这里统一通知它们重新加载。
                    NotificationCenter.default.post(name: .qunshaoEngineReady, object: nil)
                    Task { await self.refreshStatus() }
                }
            }, onExit: { [weak self] code in
                Task { @MainActor in
                    guard let self, case .running = self.state else { return }
                    self.state = .exited(code: code)
                }
            })
        } catch {
            state = .failed("引擎启动失败：\(error.localizedDescription)")
        }
    }

    func refreshStatus() async {
        guard let client else { return }
        do {
            let status = try await client.getStatus()
            engineVersion = status.version
            connected = status.sourceConnected
            pending = status.pending
            dryRun = status.dryRun
            latestStatus = status
            setupGuidance = SetupGuidance(status: status)
            lastError = nil
        } catch {
            lastError = error.localizedDescription
            pending = nil
            // 请求失败不是配置检查结果。未知状态不编造「未完成」，避免把已有
            // 配置误当成首次启动并自动打开可整体覆盖配置的向导；看板自身会
            // 用 lastError 显示阻塞错误。
            setupGuidance = SetupGuidance.recovering(from: setupGuidance)
        }
    }

    func getConfig() async throws -> ConfigSnapshot {
        guard let client else { throw EngineClientError.unauthorized }
        return try await client.getConfig()
    }

    func makeSetupWizardDraft() -> SetupWizardDraft? {
        latestStatus.map { SetupWizardDraft(status: $0) }
    }

    func getProfileText() async throws -> String {
        let status = try await getStatusResponse()
        return status.profile
    }

    private func getStatusResponse() async throws -> StatusResponse {
        guard let client else { throw EngineClientError.unauthorized }
        return try await client.getStatus()
    }

    // MARK: - 只读看板（第 2 步）

    func getCards(hours: Int) async throws -> CardsResponse {
        guard let client else { throw EngineClientError.unauthorized }
        return try await client.getCards(hours: hours)
    }

    func getCards(sessionID: String) async throws -> CardsResponse {
        guard let client else { throw EngineClientError.unauthorized }
        return try await client.getCards(sessionID: sessionID)
    }

    func getDeferredCards() async throws -> CardsResponse {
        guard let client else { throw EngineClientError.unauthorized }
        return try await client.getCards(lane: .deferred)
    }

    func getReviewStats(scopeHours: Int) async throws -> ReviewStats {
        guard let client else { throw EngineClientError.unauthorized }
        return try await client.getReviewStats(scopeHours: scopeHours)
    }

    func getDigestPreview(hours: Int) async throws -> DigestPreview {
        guard let client else { throw EngineClientError.unauthorized }
        return try await client.getDigestPreview(hours: hours)
    }

    func getGroups() async throws -> GroupsResponse {
        guard let client else { throw EngineClientError.unauthorized }
        return try await client.getGroups()
    }

    // MARK: - 写操作（第 3 步）

    @discardableResult
    func postReview(seq: Int64, lane: Lane, category: String = "", note: String = "") async throws -> Int64 {
        guard let client else { throw EngineClientError.unauthorized }
        let result = try await client.postReview(seq: seq, lane: lane, category: category, note: note)
        await refreshStatus()
        return result
    }

    func postReviews(seqs: [Int64], lane: Lane) async throws -> BulkAck {
        guard let client else { throw EngineClientError.unauthorized }
        let result = try await client.postReviews(seqs: seqs, lane: lane)
        await refreshStatus()
        return result
    }

    func postConfirmAuto(seqs: [Int64]) async throws -> BulkAck {
        guard let client else { throw EngineClientError.unauthorized }
        let result = try await client.postConfirmAuto(seqs: seqs)
        await refreshStatus()
        return result
    }

    @discardableResult
    func putProfile(_ text: String) async throws -> String {
        guard let client else { throw EngineClientError.unauthorized }
        return try await client.putProfile(text)
    }

    @discardableResult
    func deleteProfile() async throws -> String {
        guard let client else { throw EngineClientError.unauthorized }
        return try await client.deleteProfile()
    }

    func postConfig(_ req: ConfigPutRequest) async throws -> ConfigSaveAck {
        guard let client else { throw EngineClientError.unauthorized }
        return try await client.postConfig(req)
    }

    // MARK: - 训练 / 分析 / 规则 / 助理（第 4 步）

    func getTrain() async throws -> TrainStatus {
        guard let client else { throw EngineClientError.unauthorized }
        return try await client.getTrain()
    }

    func startTrain(targetCount: Int, targetHours: Int) async throws -> TrainStatus {
        guard let client else { throw EngineClientError.unauthorized }
        return try await client.startTrain(.init(targetCount: targetCount, targetHours: targetHours))
    }

    func stopTrain() async throws -> TrainStatus {
        guard let client else { throw EngineClientError.unauthorized }
        return try await client.stopTrain()
    }

    func abandonTrain() async throws -> TrainStatus {
        guard let client else { throw EngineClientError.unauthorized }
        return try await client.abandonTrain()
    }

    func getAnalysisStatus() async throws -> AnalysisStatus {
        guard let client else { throw EngineClientError.unauthorized }
        return try await client.getAnalysisStatus()
    }

    func startAnalysis(sessionID: String?) async throws -> AnalysisStartAck {
        guard let client else { throw EngineClientError.unauthorized }
        return try await client.startAnalysis(.init(sessionID: sessionID))
    }

    func getAnalysis(id: String) async throws -> AnalysisRecord {
        guard let client else { throw EngineClientError.unauthorized }
        return try await client.getAnalysis(id: id)
    }

    func acceptAnalysis(id: String, req: AnalysisAcceptRequest) async throws -> AnalysisAcceptAck {
        guard let client else { throw EngineClientError.unauthorized }
        return try await client.acceptAnalysis(id: id, req)
    }

    func getRules() async throws -> RulesResponse {
        guard let client else { throw EngineClientError.unauthorized }
        return try await client.getRules()
    }

    func createRule(_ req: RuleCreateRequest) async throws -> RuleMutationAck {
        guard let client else { throw EngineClientError.unauthorized }
        return try await client.createRule(req)
    }

    func updateRule(id: String, _ req: RuleUpdateRequest) async throws -> RuleMutationAck {
        guard let client else { throw EngineClientError.unauthorized }
        return try await client.updateRule(id: id, req)
    }

    func deleteRule(id: String) async throws -> RuleDeleteAck {
        guard let client else { throw EngineClientError.unauthorized }
        return try await client.deleteRule(id: id)
    }

    func replayRules(ruleIDs: [String], sampleLimit: Int? = nil) async throws -> RuleReplayResponse {
        guard let client else { throw EngineClientError.unauthorized }
        return try await client.replayRules(.init(ruleIDs: ruleIDs, sampleLimit: sampleLimit))
    }

    func assistantDraft(explanation: String, cardSeqs: [Int64] = []) async throws -> AssistantDraftResponse {
        guard let client else { throw EngineClientError.unauthorized }
        return try await client.assistantDraft(.init(explanation: explanation, cardSeqs: cardSeqs))
    }
}
