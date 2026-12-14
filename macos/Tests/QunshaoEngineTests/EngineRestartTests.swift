import XCTest
@testable import QunshaoEngine

/// 重启是验收路径的收尾动作（向导保存后「立即重启」），必须单独锁死。
/// 历史上这些用例一个都没写，于是同一个 EngineProcess 实例第二次 start() 时
/// 复用了已启动过的 Process、handshakeDelivered 永不复位，重启静默失败：
/// 引擎照旧跑旧配置，界面上只看得到「配置已保存」。
final class EngineRestartTests: XCTestCase {
    private var tempDir: URL!

    override func setUpWithError() throws {
        tempDir = FileManager.default.temporaryDirectory
            .appendingPathComponent("qunshao-restart-test-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: tempDir, withIntermediateDirectories: true)
    }

    override func tearDownWithError() throws {
        try? FileManager.default.removeItem(at: tempDir)
    }

    /// 把每次启动的次数写进一个自增文件，方便断言「真的是新进程」。
    private func makeFakeEngine(_ name: String, _ body: String) throws -> URL {
        let url = tempDir.appendingPathComponent(name)
        try ("#!/bin/sh\n" + body).write(to: url, atomically: true, encoding: .utf8)
        try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: url.path)
        return url
    }

    private func waitUntil(_ timeout: TimeInterval, _ condition: @escaping () -> Bool) -> Bool {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if condition() { return true }
            Thread.sleep(forTimeInterval: 0.05)
        }
        return condition()
    }

    /// 一次「保存后立即重启」的完整语义：
    /// 旧进程真的被收掉 → 新进程起来 → 第二次握手仍然交付。
    func testStopThenStartLaunchesNewEngineAndDeliversSecondHandshake() throws {
        let counter = tempDir.appendingPathComponent("runs.txt")
        try "0".write(to: counter, atomically: true, encoding: .utf8)
        let script = try makeFakeEngine("engine", """
        N=$(cat COUNTER); N=$((N+1)); printf '%s' "$N" > COUNTER
        echo '{"pid":0,"panel_url":"http://127.0.0.1:1/","token_path":"/tmp/t","config_path":"/tmp/c","version":"0.0.0","api":1}'
        trap 'exit 0' TERM
        while :; do sleep 0.05; done
        """.replacingOccurrences(of: "COUNTER", with: counter.path))

        let process = EngineProcess(binaryURL: script, workingDirectory: tempDir)
        let handshakes = HandshakeCountBox()
        try process.start(
            onHandshake: { _ in handshakes.increment() },
            onExit: { _ in }
        )
        XCTAssertEqual(waitUntil(5) { handshakes.value == 1 }, true, "首次握手必须交付")
        XCTAssertEqual((try String(contentsOf: counter, encoding: .utf8)).trimmingCharacters(in: .whitespacesAndNewlines), "1")

        let firstPID = process.processIdentifier
        XCTAssertTrue(process.stop(gracePeriod: 5), "stop 应在宽限期内体面收掉引擎")
        XCTAssertTrue(waitUntil(3) { !process.isRunning }, "stop 后旧进程不应仍在运行")

        // 关键：同一个实例再次 start（这正是向导「立即重启」走的路径）。
        try process.start(
            onHandshake: { _ in handshakes.increment() },
            onExit: { _ in }
        )
        XCTAssertEqual(waitUntil(8) { handshakes.value == 2 }, true,
                       "重启后第二次握手必须再次交付（历史上被 handshakeDelivered 吞掉）")
        XCTAssertEqual((try String(contentsOf: counter, encoding: .utf8)).trimmingCharacters(in: .whitespacesAndNewlines), "2",
                       "必须是新启动的进程，而不是复用旧 Process 的空操作")
        XCTAssertTrue(waitUntil(3) { process.isRunning }, "新引擎应处于运行状态")
        XCTAssertNotEqual(process.processIdentifier, firstPID, "新引擎必须是另一个进程")
        _ = process.stop(gracePeriod: 5)
    }

    /// 重启时旧引擎没在跑（例如已被外力杀掉）：start 仍必须成功，不能静默失败。
    func testStartSucceedsAfterEngineAlreadyExited() throws {
        let script = try makeFakeEngine("engine-shortlived", """
        echo '{"pid":0,"panel_url":"http://127.0.0.1:1/","token_path":"/tmp/t","config_path":"/tmp/c","version":"0.0.0","api":1}'
        exit 0
        """)
        let process = EngineProcess(binaryURL: script, workingDirectory: tempDir)
        let handshakes = HandshakeCountBox()
        try process.start(onHandshake: { _ in handshakes.increment() }, onExit: { _ in })
        XCTAssertEqual(waitUntil(5) { handshakes.value == 1 }, true)
        XCTAssertTrue(waitUntil(3) { !process.isRunning }, "假引擎应立即退出")

        try process.start(onHandshake: { _ in handshakes.increment() }, onExit: { _ in })
        XCTAssertEqual(waitUntil(5) { handshakes.value == 2 }, true,
                       "旧引擎已退出后再次 start，握手仍须交付")
    }

    /// stderr 必须跟着新进程继续进日志，不能因为重启而断掉。
    func testRestartKeepsWritingStderrLog() throws {
        let logURL = tempDir.appendingPathComponent("console.log")
        let script = try makeFakeEngine("engine-logging", """
        echo '{"pid":0,"panel_url":"http://127.0.0.1:1/","token_path":"/tmp/t","config_path":"/tmp/c","version":"0.0.0","api":1}'
        echo "run-marker-$$" >&2
        trap 'exit 0' TERM
        while :; do sleep 0.05; done
        """)
        let process = EngineProcess(binaryURL: script, workingDirectory: tempDir, stderrLogURL: logURL)
        let handshakes = HandshakeCountBox()
        try process.start(onHandshake: { _ in handshakes.increment() }, onExit: { _ in })
        XCTAssertEqual(waitUntil(5) { handshakes.value == 1 }, true)
        XCTAssertTrue(waitUntil(5) { (try? String(contentsOf: logURL, encoding: .utf8))?.contains("run-marker-") == true },
                      "首次启动的 stderr 应写入日志")

        XCTAssertTrue(process.stop(gracePeriod: 5))
        XCTAssertTrue(waitUntil(3) { !process.isRunning })

        try process.start(onHandshake: { _ in handshakes.increment() }, onExit: { _ in })
        XCTAssertEqual(waitUntil(8) { handshakes.value == 2 }, true)
        // 重启后的新进程也必须往同一个日志文件追加。
        let deadline = Date().addingTimeInterval(5)
        var text = ""
        while Date() < deadline {
            text = (try? String(contentsOf: logURL, encoding: .utf8)) ?? ""
            if text.components(separatedBy: "run-marker-").count > 2 { break }
            Thread.sleep(forTimeInterval: 0.1)
        }
        XCTAssertGreaterThanOrEqual(
            text.components(separatedBy: "run-marker-").count, 3,
            "重启后的 stderr 仍应追加到同一个日志文件（两次启动都应留下痕迹）"
        )
        _ = process.stop(gracePeriod: 5)
    }
}

/// 用锁包一层，避免在并发闭包里直接改捕获变量（与 EngineProcessTests 同风格）。
final class HandshakeCountBox: @unchecked Sendable {
    private let lock = NSLock()
    private var stored = 0
    func increment() {
        lock.lock(); stored += 1; lock.unlock()
    }
    var value: Int {
        lock.lock(); defer { lock.unlock() }
        return stored
    }
}
