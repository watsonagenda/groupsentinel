import SwiftUI
import QunshaoEngine

/// 第 1 步的最小界面：引擎是否在线、版本、消息引擎连接、待定数。
struct ContentView: View {
    @ObservedObject var model: EngineViewModel

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            HStack(spacing: 10) {
                Circle()
                    .fill(statusColor)
                    .frame(width: 10, height: 10)
                Text(statusText)
                    .font(.headline)
                Spacer()
                if !model.dryRun {
                    Text("演练已关闭")
                        .font(.caption)
                        .padding(.horizontal, 8)
                        .padding(.vertical, 3)
                        .background(Color.orange.opacity(0.2))
                        .clipShape(Capsule())
                }
            }

            if case .running(let handshake) = model.state {
                VStack(alignment: .leading, spacing: 6) {
                    row("引擎版本", model.engineVersion.isEmpty ? handshake.version : model.engineVersion)
                    row("消息引擎", model.connected ? "在线" : "离线")
                    row("待定", "\(model.pending) 条")
                    configDirectoryRow((handshake.configPath as NSString).deletingLastPathComponent)
                }
            }

            if let error = model.lastError {
                Text(error)
                    .font(.callout)
                    .foregroundStyle(.red)
                    .fixedSize(horizontal: false, vertical: true)
            }

            if case .exited(let code) = model.state {
                exitNotice(for: EngineExit.info(code: code))
            }
            if case .failed(let message) = model.state {
                exitNotice(for: EngineExit.info(message: message))
            }

            Spacer()

            HStack {
                Button("刷新状态") {
                    Task { await model.refreshStatus() }
                }
                .disabled(!isRunning)
                Button("规则或裁决已变化，刷新看板") {
                    NotificationCenter.default.post(name: .qunshaoDataChanged, object: nil)
                }
                .disabled(!isRunning)
                if !isRunning {
                    Button("重启引擎") { model.restart() }
                }
            }
        }
        .padding(24)
    }

    private var isRunning: Bool {
        if case .running = model.state { return true }
        return false
    }

    private var statusColor: Color {
        switch model.state {
        case .running: return model.connected ? .green : .yellow
        case .starting, .idle: return .gray
        case .exited, .failed: return .red
        }
    }

    private var statusText: String {
        switch model.state {
        case .idle: return "准备启动"
        case .starting: return "引擎启动中…"
        case .running: return "引擎在线"
        case .exited: return "引擎已退出"
        case .failed: return "引擎已退出"
        }
    }

    private func row(_ title: String, _ value: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Text(title)
                .foregroundStyle(.secondary)
                .frame(width: 72, alignment: .leading)
            Text(value)
                .textSelection(.enabled)
        }
        .font(.callout)
    }

    /// 引擎退出 / 启动失败的醒目提示。
    /// 光写「退出码 N」对用户没用，要说清发生了什么、后果、下一步。
    private func exitNotice(for info: EngineExitInfo) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                Image(systemName: "exclamationmark.triangle.fill")
                    .foregroundStyle(.red)
                Text(info.title)
                    .font(.headline)
                    .foregroundStyle(.red)
                Spacer()
            }
            Text(info.detail)
                .font(.callout)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
                .textSelection(.enabled)
            if !info.actions.isEmpty {
                HStack(spacing: 8) {
                    if info.actions.contains(.restart) {
                        Button("重启引擎") { model.restart() }
                            .controlSize(.small)
                    }
                    if info.actions.contains(.openLog) {
                        Button("查看引擎日志") { openEngineLog() }
                            .controlSize(.small)
                            .disabled(!engineLogExists)
                    }
                }
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color.red.opacity(0.08))
        .clipShape(RoundedRectangle(cornerRadius: 8))
    }

    /// 在 Finder 里定位引擎日志，用户能直接拖给 Claude/Codex 看。
    /// 引擎日志是否已生成。没生成时不给「查看日志」入口（点了没用）。
    private var engineLogExists: Bool {
        let dir = model.configDirectory
        if dir.isEmpty { return false }
        return FileManager.default.fileExists(
            atPath: URL(fileURLWithPath: dir).appendingPathComponent(Self.engineLogName).path
        )
    }

    /// 配置目录那一行：路径可复制，并给一个「在 Finder 中打开」的按钮。
    /// 首次启动引导拍板前，这是用户找到 config.yaml 的主要途径。
    private func configDirectoryRow(_ dir: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Text("配置目录")
                .foregroundStyle(.secondary)
                .frame(width: 72, alignment: .leading)
            Text(dir)
                .textSelection(.enabled)
            Spacer(minLength: 8)
            Button {
                openConfigDirectory(dir)
            } label: {
                Image(systemName: "folder")
                    .font(.callout)
            }
            .buttonStyle(.borderless)
            .help("在 Finder 中打开配置目录（config.yaml 在这里）")
            // 图标按钮必须有无障碍标签：读屏对 SF Symbol 的描述不可靠
            // （folder 会被读成「移动」），文字得自己说清。
            .accessibilityLabel("在 Finder 中打开配置目录")
            .disabled(dir.isEmpty)
        }
        .font(.callout)
    }

    /// 在 Finder 里定位并选中 config.yaml（若已生成），否则打开目录本身。
    private func openConfigDirectory(_ dir: String) {
        guard !dir.isEmpty else { return }
        var url = URL(fileURLWithPath: dir).appendingPathComponent("config.yaml")
        if !FileManager.default.fileExists(atPath: url.path) {
            url = URL(fileURLWithPath: dir) // 还没有 config.yaml 时打开目录
        }
        NSWorkspace.shared.activateFileViewerSelecting([url])
    }

    /// 引擎日志文件名（与引擎 stderr 落盘处的命名一致）。
    private static let engineLogName = "app-console.log"

    /// 在 Finder 里定位引擎日志，用户能直接拖给 Claude/Codex 看。
    /// 引擎退出后 state 不再是 running，所以用握手时缓存的配置目录。
    private func openEngineLog() {
        let dir = model.configDirectory
        if dir.isEmpty { return }
        var url = URL(fileURLWithPath: dir).appendingPathComponent(Self.engineLogName)
        // 日志还没生成（引擎从未成功启动）时，改为打开配置目录本身，
        // 免得 activateFileViewerSelecting 拿到不存在的路径后什么都不做。
        if !FileManager.default.fileExists(atPath: url.path) {
            url = URL(fileURLWithPath: dir)
        }
        NSWorkspace.shared.activateFileViewerSelecting([url])
    }
}

private extension Notification.Name {
    static let qunshaoDataChanged = Notification.Name("QunshaoDataChanged")
}


/// 引擎握手完成、`EngineClient` 已就绪时发出。
/// 看板等视图的 `.task` 可能在引擎就绪前就跑完了，那时 client 还是 nil，
/// 请求根本发不出去；靠这个通知让它们重新加载，而不是让用户手点重试。
extension Notification.Name {
    static let qunshaoEngineReady = Notification.Name("QunshaoEngineReady")
}
