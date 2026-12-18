import Foundation

/// 消息引擎生命周期命令只允许固定动作；不经过 shell，参数也不由用户输入拼接。
public struct MessageEngineCommand: Sendable {
    public enum Action: CaseIterable, Sendable {
        case status
        case install
    }

    public struct Status: Decodable, Sendable {
        public let version: String?
        public let installed: Bool
        public let restorable: Bool
    }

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

    public func run(_ action: Action) async throws -> String {
        try Task.checkCancellation()

        let timeout = timeoutOverride ?? Self.defaultTimeout(for: action)
        let result: EngineCommandRuntime.Result
        do {
            result = try await EngineCommandRuntime.run(
                executableURL: binaryURL,
                arguments: arguments(for: action),
                currentDirectoryURL: workingDirectory.resolvingSymlinksInPath(),
                timeout: timeout
            )
        } catch EngineCommandRuntime.Failure.timedOut {
            throw MessageEngineCommandError.timeout
        }

        let stdout = String(data: result.stdout, encoding: .utf8)?
            .trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        let stderr = String(data: result.stderr, encoding: .utf8)?
            .trimmingCharacters(in: .whitespacesAndNewlines) ?? ""

        guard result.exitStatus == 0 else {
            throw MessageEngineCommandError.failed(stderr.isEmpty ? stdout : stderr)
        }
        return stdout
    }

    private static func defaultTimeout(for action: Action) -> TimeInterval {
        switch action {
        case .status: return 3
        case .install: return 30
        }
    }

    private func arguments(for action: Action) -> [String] {
        switch action {
        case .status:
            return ["msgengine-status"]
        case .install:
            return ["msgengine-install", "-c", "config.yaml"]
        }
    }
}

public enum MessageEngineCommandError: LocalizedError {
    case failed(String)
    case timeout

    public var errorDescription: String? {
        switch self {
        case .failed(let message):
            return message.isEmpty ? "消息引擎命令执行失败" : message
        case .timeout:
            return "消息引擎命令超时"
        }
    }
}
