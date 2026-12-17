import Foundation

/// 还原 QQ 只允许走随应用打包的受控引擎二进制；不经过 shell。
public struct RestoreQQAction: Sendable {
    private let binaryURL: URL
    private let workingDirectory: URL

    public init?(binaryURL: URL?, workingDirectory: URL) {
        guard let binaryURL, workingDirectory.isFileURL, !workingDirectory.path.isEmpty else { return nil }
        self.binaryURL = binaryURL
        self.workingDirectory = workingDirectory
    }

    public func run() async throws -> String {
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
                throw RestoreQQError.failed(stderr.isEmpty ? stdout : stderr)
            }
            return stdout.isEmpty ? "QQ 入口已还原" : stdout
        } catch {
            if process.isRunning {
                process.terminate()
            }
            throw error
        }
    }
}

public enum RestoreQQError: LocalizedError {
    case failed(String)

    public var errorDescription: String? {
        switch self {
        case .failed(let message):
            return message.isEmpty ? "还原 QQ 失败" : message
        }
    }
}
