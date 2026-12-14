import AppKit
import SwiftUI
import QunshaoEngine

// 第 1 步：Swift 骨架 + 进程管理。
// 只显示引擎在线/版本；关窗、⌘Q、Dock 右键退出共用一份 SIGTERM→同步等待。

@main
struct QunshaoApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) private var appDelegate
    @StateObject private var model = EngineViewModel()
    @State private var activeTab: AppTab? = .board

    var body: some Scene {
        WindowGroup("群哨（预览）") {
            TabView(selection: $activeTab) {
                BoardView(model: model)
                    .tabItem { Label("看板", systemImage: "rectangle.split.3x1") }
                    .tag(AppTab.board)
                TrainingView(model: model)
                    .tabItem { Label("训练", systemImage: "graduationcap") }
                    .tag(AppTab.training)
                AnalysisView(model: model)
                    .tabItem { Label("分析", systemImage: "wand.and.stars") }
                    .tag(AppTab.analysis)
                RulesView(model: model)
                    .tabItem { Label("机制", systemImage: "text.badge.checkmark") }
                    .tag(AppTab.rules)
                AssistantView(model: model)
                    .tabItem { Label("助理", systemImage: "bubble.left.and.text.bubble.right") }
                    .tag(AppTab.assistant)
                SettingsView(model: model)
                    .tabItem { Label("设置", systemImage: "gearshape") }
                    .tag(AppTab.settings)
                ContentView(model: model)
                    .tabItem { Label("引擎", systemImage: "cpu") }
                    .tag(AppTab.engine)
            }
            .tabViewStyle(.automatic)
            .safeAreaInset(edge: .top, spacing: 0) {
                // 只在真的缺项时显示；status 请求失败时 ViewModel 给的是
                // 「未知即未完成」的保守值，填齐后由下一次 status 刷新清除。
                if let guidance = model.setupGuidance, !guidance.isComplete {
                    SetupGuidanceBanner(
                        guidance: guidance,
                        configDirectory: model.configDirectory,
                        onFillSettings: {
                            NotificationCenter.default.post(
                                name: .qunshaoSelectTab,
                                object: nil,
                                userInfo: ["tab": AppTab.settings.rawValue]
                            )
                        },
                        onOpenConfig: openConfigDirectory
                    )
                }
            }
            .frame(minWidth: 720, minHeight: 440)
            .onAppear { model.startIfNeeded() }
            .onReceive(NotificationCenter.default.publisher(for: .qunshaoSelectTab)) { note in
                if let raw = note.userInfo?["tab"] as? String, let tab = AppTab(rawValue: raw) {
                    activeTab = tab
                }
            }
        }
        .defaultSize(width: 860, height: 540)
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

enum AppTab: String, Hashable {
    case board, training, analysis, rules, assistant, settings, engine
}

extension Notification.Name {
    static let qunshaoSelectTab = Notification.Name("QunshaoSelectTab")
}

/// 「去填写」→ 切到设置页。用通知把选择请求送到持有 TabView 状态的场景层，
/// 而不是把内部 Binding 塞进 Environment（macOS 上不可靠）。
extension SetupGuidanceBanner {
    static let selectSettingsNotification = Notification.Name("QunshaoSelectTab")
}

/// 未填齐必填配置时常驻；填齐后由 ViewModel 重新读取 status 自动消失。
private struct SetupGuidanceBanner: View {
    let guidance: SetupGuidance
    let configDirectory: String
    let onFillSettings: () -> Void
    let onOpenConfig: (String) -> Void

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            Image(systemName: "exclamationmark.triangle.fill")
                .foregroundStyle(.orange)
                .accessibilityLabel("配置未完成")
            VStack(alignment: .leading, spacing: 2) {
                Text(guidance.title)
                    .font(.headline)
                Text(guidance.detail)
                    .font(.footnote)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .textSelection(.enabled)
            }
            Spacer(minLength: 8)
            Button("打开配置", action: { onOpenConfig(configDirectory) })
                .controlSize(.small)
                .disabled(configDirectory.isEmpty)
                .accessibilityLabel("在 Finder 中打开配置文件")
            Button("去填写", action: onFillSettings)
                .controlSize(.small)
        }
        // 注意：不要用 accessibilityElement(children: .combine) 把横幅合成一个元素，
        // 那样两个按钮就不再是独立可点控件，真实用户也用不了。
        .accessibilityElement(children: .contain)
        .padding(.horizontal, 16)
        .padding(.vertical, 10)
        .background(Color.orange.opacity(0.12))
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
    @Published private(set) var pending: Int = 0
    @Published private(set) var dryRun: Bool = true
    @Published private(set) var setupGuidance: SetupGuidance?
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
            setupGuidance = SetupGuidance(status: status)
        } catch {
            lastError = error.localizedDescription
        }
    }

    func getConfig() async throws -> ConfigSnapshot {
        guard let client else { throw EngineClientError.unauthorized }
        return try await client.getConfig()
    }

    func getProfileText() async throws -> String {
        let status = try await getStatusResponse()
        return status.profile
    }

    func refreshSetupGuidance() async {
        guard client != nil else { return }
        do {
            setupGuidance = SetupGuidance(status: try await getStatusResponse())
            lastError = nil
        } catch {
            // status 请求失败时不能把「不知道」伪装成「配置已完整」。
            if setupGuidance == nil {
                setupGuidance = SetupGuidance(status: .placeholder)
            }
        }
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
        return try await client.postReview(seq: seq, lane: lane, category: category, note: note)
    }

    func postReviews(seqs: [Int64], lane: Lane) async throws -> BulkAck {
        guard let client else { throw EngineClientError.unauthorized }
        return try await client.postReviews(seqs: seqs, lane: lane)
    }

    func postConfirmAuto(seqs: [Int64]) async throws -> BulkAck {
        guard let client else { throw EngineClientError.unauthorized }
        return try await client.postConfirmAuto(seqs: seqs)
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
