import AppKit
import SwiftUI
import QunshaoEngine

// 第 1 步：Swift 骨架 + 进程管理。
// 只显示引擎在线/版本；关窗、⌘Q、Dock 右键退出共用一份 SIGTERM→同步等待。

@main
struct QunshaoApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) private var appDelegate
    @StateObject private var model = EngineViewModel()

    var body: some Scene {
        WindowGroup("群哨（预览）") {
            TabView {
                BoardView(model: model)
                    .tabItem { Label("看板", systemImage: "rectangle.split.3x1") }
                SettingsView(model: model)
                    .tabItem { Label("设置", systemImage: "gearshape") }
                ContentView(model: model)
                    .tabItem { Label("引擎", systemImage: "cpu") }
            }
            .frame(minWidth: 720, minHeight: 440)
            .onAppear { model.startIfNeeded() }
        }
        .defaultSize(width: 860, height: 540)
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
                    self.state = .running(handshake)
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

    private func getStatusResponse() async throws -> StatusResponse {
        guard let client else { throw EngineClientError.unauthorized }
        return try await client.getStatus()
    }

    // MARK: - 只读看板（第 2 步）

    func getCards(hours: Int) async throws -> CardsResponse {
        guard let client else { throw EngineClientError.unauthorized }
        return try await client.getCards(hours: hours)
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
}
