import Foundation

/// 引擎进程的生命周期状态（UI 只做投影，不推断）。
public enum EngineState: Equatable, Sendable {
    case idle
    case starting
    case running(Handshake)
    case exited(code: Int32)
    case failed(String)
}

/// 进程管理的抽象，便于用 /bin/sleep 之类假引擎做单测。
/// 刻意不 import SwiftUI。
public protocol EngineManaging: AnyObject {
    /// 启动引擎；成功后回调在握手行到达时触发。
    func start(onHandshake: @escaping @Sendable (Handshake) -> Void,
               onExit: @escaping @Sendable (Int32) -> Void) throws
    /// 优雅退出：SIGTERM → 等待 → 超时 SIGKILL。返回是否在超时前正常退出。
    @discardableResult
    func stop(gracePeriod: TimeInterval) -> Bool
    var isRunning: Bool { get }
    var processIdentifier: Int32 { get }
}

/// 真引擎实现：直接 exec 二进制（绝不经过 `sh -c`），
/// 持续消费 stdout/stderr（不读会把管道写满卡死引擎）。
public final class EngineProcess: EngineManaging, @unchecked Sendable {
    public static let handshakeTimeout: TimeInterval = 30
    public static let defaultGracePeriod: TimeInterval = 10

    private let binaryURL: URL
    private let workingDirectory: URL
    private let stderrLogURL: URL?
    /// `Process` 实例不能重复启动。这里让同一个 EngineProcess 在 stop 后
    /// 重建进程与管道，保证重复 start 的语义明确；当前 App 的向导路径
    /// 每次仍会新建实例。
    private var process = Process()
    private var stdoutPipe = Pipe()
    private var stderrPipe = Pipe()
    private let queue = DispatchQueue(label: "com.watsonagenda.qunshao.engineproc")
    private var stdoutBuffer = Data()
    /// 只对「这一次启动」有效：重启后必须再次交付握手，否则壳会停在旧会话上。
    private var handshakeDelivered = false

    public init(binaryURL: URL, workingDirectory: URL, stderrLogURL: URL? = nil) {
        self.binaryURL = binaryURL
        self.workingDirectory = workingDirectory
        self.stderrLogURL = stderrLogURL
    }

    public var isRunning: Bool { process.isRunning }
    public var processIdentifier: Int32 { process.processIdentifier }

    public func start(onHandshake: @escaping @Sendable (Handshake) -> Void,
                      onExit: @escaping @Sendable (Int32) -> Void) throws {
        // 即使调用方复用 EngineProcess，也必须为新会话重建进程与管道；
        // 旧管道回调不能继续写已经失效的文件描述符。
        process = Process()
        // 旧管道上的回调指向已经死掉的文件描述符，先摘掉再整套换新，
        // 否则上一轮的残留数据会混进新一次握手的解析。
        stdoutPipe.fileHandleForReading.readabilityHandler = nil
        stderrPipe.fileHandleForReading.readabilityHandler = nil
        stdoutPipe = Pipe()
        stderrPipe = Pipe()
        stdoutBuffer.removeAll()
        handshakeDelivered = false
        process.executableURL = binaryURL
        process.arguments = ["app", "--managed"]
        // CWD 必须是配置目录，否则 storage.path 相对路径会分叉出第二份 data/。
        process.currentDirectoryURL = workingDirectory
        process.standardInput = FileHandle.nullDevice
        process.standardOutput = stdoutPipe
        process.standardError = stderrPipe

        var env = ProcessInfo.processInfo.environment
        // 告诉引擎「谁是我」：壳被强杀时引擎据此收尾，不留孤儿。
        env["QUNSHAO_PARENT_PID"] = String(ProcessInfo.processInfo.processIdentifier)
        // 壳选择的 cwd 就是配置目录；显式传给引擎，避免握手回落到默认目录。
        env["QUNSHAO_DIR"] = workingDirectory.path
        process.environment = env

        stdoutPipe.fileHandleForReading.readabilityHandler = { [weak self] handle in
            let chunk = handle.availableData
            guard let self, !chunk.isEmpty else { return }
            self.queue.async { self.consumeStdout(chunk, onHandshake: onHandshake) }
        }
        stderrPipe.fileHandleForReading.readabilityHandler = { [weak self] handle in
            let chunk = handle.availableData
            guard let self, !chunk.isEmpty else { return }
            self.queue.async { self.appendStderr(chunk) }
        }
        process.terminationHandler = { proc in
            onExit(proc.terminationStatus)
        }
        try process.run()
    }

    /// 追加 stderr 到 app-console.log 同款文件，并保留实时日志给控制台。
    private func appendStderr(_ chunk: Data) {
        if let url = stderrLogURL {
            if let fh = try? FileHandle(forWritingTo: url) {
                defer { try? fh.close() }
                _ = try? fh.seekToEnd()
                try? fh.write(contentsOf: chunk)
            } else {
                try? chunk.write(to: url)
            }
        }
        FileHandle.standardError.write(chunk)
    }

    /// stdout 按行切；第一个合法握手行只交付一次，其余行忽略（可能混有日志）。
    private func consumeStdout(_ chunk: Data, onHandshake: @escaping @Sendable (Handshake) -> Void) {
        guard !handshakeDelivered else { return }
        stdoutBuffer.append(chunk)
        while let newline = stdoutBuffer.firstIndex(of: 0x0A) {
            let lineData = stdoutBuffer[..<newline]
            stdoutBuffer.removeSubrange(...newline)
            guard let line = String(data: lineData, encoding: .utf8) else { continue }
            if let handshake = Handshake.parse(line: line) {
                handshakeDelivered = true
                stdoutPipe.fileHandleForReading.readabilityHandler = nil
                onHandshake(handshake)
                return
            }
        }
    }

    @discardableResult
    public func stop(gracePeriod: TimeInterval = EngineProcess.defaultGracePeriod) -> Bool {
        guard process.isRunning else { return true }
        let pid = process.processIdentifier
        // SIGTERM：让引擎走完整收尾（停监督器、停伴生进程）。
        // 先给进程组发，再补一发给引擎本身：引擎若自己 fork 了伴生进程，
        // 只打主 PID 会留下它们的子进程。
        // 只有当子进程确实是自己的进程组组长时才打整个组（Process 通常会把
        // 子进程设为新组长；若与测试进程同组，说明这一轮没有新组长，
        // 此时打 -pid 会打到自己所在的组，必须退回只打主 PID）。
        let childIsLeader = getpgid(pid) == pid
        if childIsLeader && kill(-pid, SIGTERM) != 0 {
            process.terminate()
        } else {
            kill(pid, SIGTERM)
        }
        let deadline = Date().addingTimeInterval(gracePeriod)
        while process.isRunning && Date() < deadline {
            Thread.sleep(forTimeInterval: 0.1)
        }
        if process.isRunning {
            if childIsLeader {
                kill(-pid, SIGKILL)
            }
            kill(pid, SIGKILL)
            return false
        }
        return true
    }
}
