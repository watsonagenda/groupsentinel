import AppKit
import SwiftUI
import QunshaoEngine
import QunshaoDesign

/// 设置页顶部的引擎状态区。保持可嵌入，不再承担独立页面外壳。
struct ContentView: View {
    @ObservedObject var model: EngineViewModel

    var body: some View {
        VStack(alignment: .leading, spacing: Spacing.m) {
            HStack(spacing: Spacing.s) {
                DesignStatusDot(level: statusLevel)
                Text(statusText)
                    .font(TypographyRole.heading.font)
                    .foregroundStyle(DesignColor.text)
                Spacer(minLength: Spacing.s)
                if !isRunning && !isStarting {
                    Button("重启引擎") { model.restart() }
                }
                Button {
                    Task { await model.refreshStatus() }
                } label: {
                    Image(systemName: "arrow.clockwise")
                }
                .buttonStyle(.borderless)
                .help("刷新引擎状态")
                .accessibilityLabel("刷新引擎状态")
                .disabled(!isRunning)
            }

            if !model.dryRun && isRunning {
                StatusNotice(
                    level: .warning,
                    message: "演练已关闭：之后的即时判定会真正发到唯一目标群。"
                )
            }

            if case .running(let handshake) = model.state {
                row("引擎版本", model.engineVersion.isEmpty ? handshake.version : model.engineVersion)
                row("消息引擎", model.connected ? "在线" : "离线")
                row("待定", pendingText)
            }

            if !model.configDirectory.isEmpty {
                configDirectoryRow(model.configDirectory)
            }

            if let error = model.lastError {
                StatusNotice(level: .danger, message: error)
            }

            if case .exited(let code) = model.state {
                exitNotice(for: EngineExit.info(code: code))
            }
            if case .failed(let message) = model.state {
                exitNotice(for: EngineExit.info(message: message))
            }

            if isRunning {
                HStack(spacing: Spacing.s) {
                    Button("重启引擎") { model.restart() }
                    if engineLogExists {
                        Button("查看引擎日志") { openEngineLog() }
                    }
                }
            }
        }
    }

    private var isRunning: Bool {
        if case .running = model.state { return true }
        return false
    }

    private var isStarting: Bool {
        if case .starting = model.state { return true }
        return false
    }

    private var statusLevel: NoticeLevel {
        switch model.state {
        case .running: return model.connected ? .success : .warning
        case .starting, .idle: return .info
        case .exited, .failed: return .danger
        }
    }

    private var statusText: String {
        switch model.state {
        case .idle: return "准备启动"
        case .starting: return "引擎启动中…"
        case .running: return "引擎在线"
        case .exited, .failed: return "引擎已退出"
        }
    }

    private var pendingText: String {
        if let pending = model.pending {
            return "\(pending) 条"
        }
        return model.lastError == nil ? "读取中" : "未知"
    }

    private func row(_ title: String, _ value: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: Spacing.s) {
            Text(title)
                .foregroundStyle(DesignColor.textSecondary)
                .frame(width: LayoutMetrics.labelColumnWidth, alignment: .leading)
            Text(value)
                .foregroundStyle(DesignColor.text)
                .textSelection(.enabled)
        }
        .font(TypographyRole.body.font)
    }

    private func exitNotice(for info: EngineExitInfo) -> some View {
        StatusNotice(
            level: .danger,
            title: info.title,
            message: info.detail,
            actionTitle: info.actions.contains(.openLog) && engineLogExists ? "查看引擎日志" : nil,
            action: info.actions.contains(.openLog) && engineLogExists ? { openEngineLog() } : nil
        )
    }

    private var engineLogExists: Bool {
        let dir = model.configDirectory
        if dir.isEmpty { return false }
        return FileManager.default.fileExists(
            atPath: URL(fileURLWithPath: dir).appendingPathComponent(Self.engineLogName).path
        )
    }

    private func configDirectoryRow(_ dir: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: Spacing.s) {
            Text("配置目录")
                .foregroundStyle(DesignColor.textSecondary)
                .frame(width: LayoutMetrics.labelColumnWidth, alignment: .leading)
            Text(dir)
                .foregroundStyle(DesignColor.text)
                .textSelection(.enabled)
            Spacer(minLength: Spacing.s)
            Button {
                openConfigDirectory(dir)
            } label: {
                Image(systemName: "folder")
                    .font(TypographyRole.body.font)
            }
            .buttonStyle(.borderless)
            .help("在 Finder 中打开配置目录（config.yaml 在这里）")
            .accessibilityLabel("在 Finder 中打开配置目录")
            .disabled(dir.isEmpty)
        }
        .font(TypographyRole.body.font)
    }

    private func openConfigDirectory(_ dir: String) {
        guard !dir.isEmpty else { return }
        var url = URL(fileURLWithPath: dir).appendingPathComponent("config.yaml")
        if !FileManager.default.fileExists(atPath: url.path) {
            url = URL(fileURLWithPath: dir)
        }
        NSWorkspace.shared.activateFileViewerSelecting([url])
    }

    private static let engineLogName = "app-console.log"

    private func openEngineLog() {
        let dir = model.configDirectory
        guard !dir.isEmpty else { return }
        var url = URL(fileURLWithPath: dir).appendingPathComponent(Self.engineLogName)
        if !FileManager.default.fileExists(atPath: url.path) {
            url = URL(fileURLWithPath: dir)
        }
        NSWorkspace.shared.activateFileViewerSelecting([url])
    }
}

extension Notification.Name {
    static let qunshaoEngineReady = Notification.Name("QunshaoEngineReady")
}
