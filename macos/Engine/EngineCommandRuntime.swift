import Foundation

/// 固定生命周期命令共享的管道收口与进程终止兜底。
enum EngineCommandRuntime {
    static func collectOutput(_ handle: FileHandle) async -> Data {
        await withCheckedContinuation { continuation in
            let buffer = PipeReadBuffer()
            handle.readabilityHandler = { fileHandle in
                let chunk = fileHandle.availableData
                if chunk.isEmpty {
                    fileHandle.readabilityHandler = nil
                    continuation.resume(returning: buffer.value)
                } else {
                    buffer.append(chunk)
                }
            }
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

private final class PipeReadBuffer: @unchecked Sendable {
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
