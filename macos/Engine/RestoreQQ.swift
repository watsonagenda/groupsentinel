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

        let result: EngineCommandRuntime.Result
        do {
            result = try await EngineCommandRuntime.run(
                executableURL: binaryURL,
                arguments: ["msgengine-restore"],
                currentDirectoryURL: workingDirectory,
                timeout: timeoutOverride ?? Self.defaultTimeout
            )
        } catch EngineCommandRuntime.Failure.timedOut {
            throw RestoreQQError.timeout
        }

        let stdout = String(data: result.stdout, encoding: .utf8)?
            .trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let stderr = String(data: result.stderr, encoding: .utf8)?
            .trimmingCharacters(in: .whitespacesAndNewlines) ?? ""

        guard result.exitStatus == 0 else {
            throw RestoreQQError.failed(stderr.isEmpty ? stdout : stderr)
        }
        return stdout.isEmpty ? "QQ 入口已还原" : stdout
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
