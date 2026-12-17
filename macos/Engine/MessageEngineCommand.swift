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
            async let stdoutData = readToEnd(stdoutPipe.fileHandleForReading)
            async let stderrData = readToEnd(stderrPipe.fileHandleForReading)

            while process.isRunning {
                try await Task.sleep(nanoseconds: 50_000_000)
            }
            let exitStatus = process.terminationStatus
            let stdout = String(data: await stdoutData, encoding: .utf8)?
                .trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            let stderr = String(data: await stderrData, encoding: .utf8)?
                .trimmingCharacters(in: .whitespacesAndNewlines) ?? ""

            guard exitStatus == 0 else {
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

    private func readToEnd(_ handle: FileHandle) async -> Data {
        await withCheckedContinuation { continuation in
            let box = ReadBuffer()
            handle.readabilityHandler = { fileHandle in
                let chunk = fileHandle.availableData
                if chunk.isEmpty {
                    fileHandle.readabilityHandler = nil
                    continuation.resume(returning: box.value)
                } else {
                    box.append(chunk)
                }
            }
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

private final class ReadBuffer: @unchecked Sendable {
    private let lock = NSLock()
    private var data = Data()

    var value: Data {
        lock.lock()
        defer { lock.unlock() }
        return data
    }

    func append(_ chunk: Data) {
        lock.lock()
        defer { lock.unlock() }
        data.append(chunk)
    }
}
