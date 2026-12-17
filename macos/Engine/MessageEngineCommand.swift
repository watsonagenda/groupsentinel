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

    public init?(binaryURL: URL?, workingDirectory: URL) {
        guard let binaryURL, binaryURL.isFileURL else { return nil }
        guard workingDirectory.isFileURL, !workingDirectory.path.isEmpty else { return nil }
        self.binaryURL = binaryURL
        self.workingDirectory = workingDirectory
    }

    public func run(_ action: Action) async throws -> String {
        let process = Process()
        process.executableURL = binaryURL
        process.arguments = arguments(for: action)
        process.currentDirectoryURL = workingDirectory.resolvingSymlinksInPath()
        process.standardInput = FileHandle.nullDevice

        let stdoutPipe = Pipe()
        let stderrPipe = Pipe()
        process.standardOutput = stdoutPipe
        process.standardError = stderrPipe
        try process.run()

        do {
            let stdout = String(
                data: stdoutPipe.fileHandleForReading.readDataToEndOfFile(),
                encoding: .utf8
            )?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            let stderr = String(
                data: stderrPipe.fileHandleForReading.readDataToEndOfFile(),
                encoding: .utf8
            )?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            process.waitUntilExit()

            guard process.terminationStatus == 0 else {
                throw MessageEngineCommandError.failed(stderr.isEmpty ? stdout : stderr)
            }
            return stdout
        } catch {
            if process.isRunning {
                process.terminate()
            }
            throw error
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

    public var errorDescription: String? {
        switch self {
        case .failed(let message):
            return message.isEmpty ? "消息引擎命令执行失败" : message
        }
    }
}
