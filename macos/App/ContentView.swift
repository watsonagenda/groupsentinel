import SwiftUI
import QunshaoEngine

/// 第 1 步的最小界面：引擎是否在线、版本、协议端连接、待定数。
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
                    row("协议端", model.connected ? "在线" : "离线")
                    row("待定", "\(model.pending) 条")
                    row("配置目录", (handshake.configPath as NSString).deletingLastPathComponent)
                }
            }

            if let error = model.lastError {
                Text(error)
                    .font(.callout)
                    .foregroundStyle(.red)
                    .fixedSize(horizontal: false, vertical: true)
            }

            if case .exited(let code) = model.state {
                Text("引擎已退出（退出码 \(code)）")
                    .foregroundStyle(.red)
            }
            if case .failed(let message) = model.state {
                Text("引擎已退出：\(message)")
                    .foregroundStyle(.red)
                    .fixedSize(horizontal: false, vertical: true)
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
