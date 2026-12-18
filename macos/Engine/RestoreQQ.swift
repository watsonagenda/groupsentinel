import Foundation

/// 还原 QQ 只允许走随应用打包的受控引擎二进制；不经过 shell。
public struct RestoreQQAction: Sendable {
    private static let defaultTimeout: TimeInterval = 30

    private let binaryURL: URL
    private let workingDirectory: URL
    private let timeoutOverride: TimeInterval?

    public init?(
        binaryURL: URL?,
        workingDirectory: URL,
        timeout: TimeInterval? = nil
    ) {
        guard let binaryURL, binaryURL.isFileURL else { return nil }
        guard workingDirectory.isFileURL, !workingDirectory.path.isEmpty else { return nil }
        self.binaryURL = binaryURL
        self.workingDirectory = workingDirectory
        self.timeoutOverride = timeout
    }

    public func run() async throws -> String {
        try Task.checkCancellation()

        let process = Process()
        process.executableURL = binaryURL
        process.arguments = ["msgengine-restore"]
        process.currentDirectoryURL = workingDirectory
        process.standardInput = FileHandle.nullDevice

        let stdoutPipe = Pipe()
        let stderrPipe = Pipe()
        process.standardOutput = stdoutPipe
        process.standardError = stderrPipe
        try process.run()

        do {
            let timeout = timeoutOverride ?? Self.defaultTimeout
            let deadline = Date().addingTimeInterval(timeout)
            while process.isRunning && Date() < deadline {
                try await Task.sleep(nanoseconds: 50_000_000)
            }
            if process.isRunning {
                throw RestoreQQError.timeout
            }

            // macOS 26 上进程退出后再调 waitUntilExit() 可能丢唤醒；isRunning 已确认结束。
            let exitStatus = process.terminationStatus
            let stdout = String(
                data: stdoutPipe.fileHandleForReading.readDataToEndOfFile(),
                encoding: .utf8
            )?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            let stderr = String(
                data: stderrPipe.fileHandleForReading.readDataToEndOfFile(),
                encoding: .utf8
            )?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""

            guard exitStatus == 0 else {
                throw RestoreQQError.failed(stderr.isEmpty ? stdout : stderr)
            }
            return stdout.isEmpty ? "QQ 入口已还原" : stdout
        } catch {
            await EngineCommandRuntime.stop(process)
            throw error
        }
    }
}

public enum RestoreQQError: LocalizedError {
    case failed(String)
    case timeout

    public var errorDescription: String? {
        switch self {
        case .failed(let message):
            return message.isEmpty ? "还原 QQ 失败" : message
        case .timeout:
            return "还原 QQ 超时"
        }
    }
}
