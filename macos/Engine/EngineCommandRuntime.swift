import Foundation

/// 固定生命周期命令共享的进程执行、管道收口与终止兜底。
enum EngineCommandRuntime {
    struct Result: Sendable {
        let exitStatus: Int32
        let stdout: Data
        let stderr: Data
    }

    enum Failure: Error {
        case timedOut
    }

    static func run(
        executableURL: URL,
        arguments: [String],
        currentDirectoryURL: URL,
        timeout: TimeInterval
    ) async throws -> Result {
        try Task.checkCancellation()

        let process = Process()
        process.executableURL = executableURL
        process.arguments = arguments
        process.currentDirectoryURL = currentDirectoryURL
        process.standardInput = FileHandle.nullDevice

        let stdoutPipe = Pipe()
        let stderrPipe = Pipe()
        process.standardOutput = stdoutPipe
        process.standardError = stderrPipe

        let deadline = Date().addingTimeInterval(timeout)
        let stdoutReader = CommandPipeReader(handle: stdoutPipe.fileHandleForReading)
        let stderrReader = CommandPipeReader(handle: stderrPipe.fileHandleForReading)
        stdoutReader.start(until: deadline)
        stderrReader.start(until: deadline)
        do {
            try process.run()
        } catch {
            stdoutReader.cancel()
            stderrReader.cancel()
            throw error
        }

        do {
            while process.isRunning && Date() < deadline {
                try await Task.sleep(nanoseconds: 50_000_000)
            }
            if process.isRunning {
                throw Failure.timedOut
            }

            // isRunning 已确认进程结束，直接读取终止状态，不重复调用 waitUntilExit()。
            let exitStatus = process.terminationStatus
            let stdout = await stdoutReader.wait()
            let stderr = await stderrReader.wait()

            switch (stdout, stderr) {
            case let (.completed(stdoutData), .completed(stderrData)):
                try Task.checkCancellation()
                return Result(
                    exitStatus: exitStatus,
                    stdout: stdoutData,
                    stderr: stderrData
                )
            case (.cancelled, _), (_, .cancelled):
                throw CancellationError()
            case (.timedOut, _), (_, .timedOut):
                throw Failure.timedOut
            }
        } catch {
            await stop(process)
            stdoutReader.cancel()
            stderrReader.cancel()
            _ = await stdoutReader.wait()
            _ = await stderrReader.wait()
            throw error
        }
    }

    /// 先 TERM，给 1 秒宽限；仍不退出就 SIGKILL，并等待终止生效。
    static func stop(_ process: Process, gracePeriod: TimeInterval = 1) async {
        guard process.isRunning else { return }
        process.terminate()

        let graceDeadline = Date().addingTimeInterval(gracePeriod)
        while process.isRunning && Date() < graceDeadline {
            await pauseIgnoringCancellation()
        }

        guard process.isRunning else { return }
        kill(process.processIdentifier, SIGKILL)

        let killDeadline = Date().addingTimeInterval(1)
        while process.isRunning && Date() < killDeadline {
            await pauseIgnoringCancellation()
        }
    }

    private static func pauseIgnoringCancellation() async {
        await withCheckedContinuation { continuation in
            DispatchQueue.global().asyncAfter(deadline: .now() + .milliseconds(50)) {
                continuation.resume()
            }
        }
    }
}

private final class CommandPipeReader: @unchecked Sendable {
    enum Outcome: Sendable {
        case completed(Data)
        case timedOut
        case cancelled
    }

    private let handle: FileHandle
    private let lock = NSLock()
    private var data = Data()
    private var outcome: Outcome?
    private var continuation: CheckedContinuation<Outcome, Never>?

    init(handle: FileHandle) {
        self.handle = handle
    }

    func start(until deadline: Date) {
        handle.readabilityHandler = { [weak self] handle in
            let chunk = handle.availableData
            guard let self else { return }
            if chunk.isEmpty {
                self.complete()
            } else {
                self.append(chunk)
            }
        }

        let delay = max(deadline.timeIntervalSinceNow, 0)
        DispatchQueue.global().asyncAfter(deadline: .now() + delay) { [weak self] in
            self?.finish(.timedOut)
        }
    }

    func wait() async -> Outcome {
        await withTaskCancellationHandler {
            await withCheckedContinuation { continuation in
                var result: Outcome?
                lock.lock()
                if let outcome {
                    result = outcome
                } else {
                    self.continuation = continuation
                }
                lock.unlock()

                if let result {
                    continuation.resume(returning: result)
                }
            }
        } onCancel: {
            cancel()
        }
    }

    func cancel() {
        finish(.cancelled)
    }

    private func append(_ chunk: Data) {
        lock.lock()
        defer { lock.unlock() }
        guard outcome == nil else { return }
        data.append(chunk)
    }

    private func complete() {
        lock.lock()
        guard outcome == nil else {
            lock.unlock()
            return
        }
        let result = Outcome.completed(data)
        outcome = result
        let waiter = continuation
        continuation = nil
        lock.unlock()

        handle.readabilityHandler = nil
        waiter?.resume(returning: result)
    }

    private func finish(_ result: Outcome) {
        lock.lock()
        guard outcome == nil else {
            lock.unlock()
            return
        }
        outcome = result
        let waiter = continuation
        continuation = nil
        lock.unlock()

        handle.readabilityHandler = nil
        waiter?.resume(returning: result)
    }
}
