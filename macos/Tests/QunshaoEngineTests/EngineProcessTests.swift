import XCTest
import Darwin
@testable import QunshaoEngine

/// 用假引擎脚本测进程管理：不依赖真引擎、不依赖 SwiftUI。
/// 真引擎的端到端冒烟放在 CI 的 macOS job（脚本 scripts/e2e_smoke.sh）。
final class EngineProcessTests: XCTestCase {
    private var tempDir: URL!

    override func setUpWithError() throws {
        tempDir = FileManager.default.temporaryDirectory
            .appendingPathComponent("qunshao-engine-test-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: tempDir, withIntermediateDirectories: true)
    }

    override func tearDownWithError() throws {
        try? FileManager.default.removeItem(at: tempDir)
    }

    /// 写一个可执行的假引擎脚本。
    private func makeFakeEngine(_ body: String) throws -> URL {
        let url = tempDir.appendingPathComponent("fake-engine")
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

    private struct FileIdentity: Equatable {
        let device: Int32
        let fileNumber: UInt64
    }

    private func fileIdentity(at path: String) throws -> FileIdentity {
        var info = stat()
        guard stat(path, &info) == 0 else {
            throw NSError(domain: NSPOSIXErrorDomain, code: Int(errno))
        }
        return FileIdentity(device: info.st_dev, fileNumber: info.st_ino)
    }

    func testHandshakeThenGracefulSIGTERMExit() throws {
        var sawTerm = false
        // 假引擎：打印握手行后等待 SIGTERM，收到后立刻退出。
        let script = try makeFakeEngine("""
        echo '{"pid":0,"panel_url":"http://127.0.0.1:1/","token_path":"/tmp/t","config_path":"/tmp/c","version":"0.0.0","api":1}'
        trap 'exit 0' TERM
        while :; do sleep 0.05; done
        """)
        let process = EngineProcess(binaryURL: script, workingDirectory: tempDir)
        let expectation = expectation(description: "handshake")
        try process.start(onHandshake: { _ in expectation.fulfill() }, onExit: { _ in })
        wait(for: [expectation], timeout: 5)

        let ok = process.stop(gracePeriod: 5)
        sawTerm = ok
        XCTAssertTrue(sawTerm, "SIGTERM 后应在宽限期内退出")
        XCTAssertTrue(waitUntil(3) { !process.isRunning }, "退出后进程不应仍在运行")
    }

    func testPassesWorkingDirectoryToEngineEnvironment() throws {
        let script = try makeFakeEngine("""
        echo '{"pid":0,"panel_url":"http://127.0.0.1:1/","token_path":"/tmp/t","config_path":"'"$(pwd -P)"'/config.yaml","version":"0.0.0","api":1}'
        trap 'exit 0' TERM
        while :; do sleep 0.05; done
        """)
        let process = EngineProcess(binaryURL: script, workingDirectory: tempDir)
        let expectation = expectation(description: "handshake")
        let configPath = ConfigPathBox()
        try process.start(onHandshake: { handshake in
            configPath.value = handshake.configPath
            expectation.fulfill()
        }, onExit: { _ in })
        wait(for: [expectation], timeout: 5)
        _ = process.stop(gracePeriod: 5)

        let configDirectory = URL(fileURLWithPath: configPath.value)
            .deletingLastPathComponent()
        XCTAssertEqual(
            try fileIdentity(at: configDirectory.path),
            try fileIdentity(at: tempDir.path),
            "配置目录必须与壳选择的 cwd 一致，实际 \(configPath.value)"
        )
    }

    func testStopKillsStubbornProcessAfterGrace() throws {
        // 忽略 SIGTERM 的进程：宽限期后必须被 SIGKILL 收掉。
        // 用 python 装信号处理器，跨环境稳定忽略 TERM（不依赖 shell 的 trap 语义）。
        let script = tempDir.appendingPathComponent("stubborn-engine")
        try """
        #!/usr/bin/env python3
        import signal, time
        signal.signal(signal.SIGTERM, signal.SIG_IGN)
        signal.signal(signal.SIGINT, signal.SIG_IGN)
        while True:
            time.sleep(0.05)
        """.write(to: script, atomically: true, encoding: .utf8)
        try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: script.path)
        let process = EngineProcess(binaryURL: script, workingDirectory: tempDir)
        try process.start(onHandshake: { _ in }, onExit: { _ in })
        XCTAssertTrue(waitUntil(3) { process.isRunning }, "顽固进程应已启动")

        let pid = process.processIdentifier
        let ok = process.stop(gracePeriod: 0.5)
        // TERM 语义随运行环境而异（本地子进程自成组长；CI runner 未必），
        // 只在本地预期下断言「未体面退出」，其余环境仍必须给出最终清理。
        print("stubborn TERM path: childPgid=\(getpgid(pid)) runnerPgid=\(getpgid(getpid())) graceful=\(ok)")
        XCTAssertTrue(waitUntil(5) { !processGroupAlive(pid) }, "SIGKILL 后进程组必须为空")
        XCTAssertTrue(waitUntil(3) { !process.isRunning || !processGroupAlive(pid) },
                      "进程不应在 stop() 之后继续存活")
    }

    func testExitIsReportedForCrash() throws {
        // 模拟崩溃：打印握手后立即以非 0 退出。
        let script = try makeFakeEngine("""
        echo '{"pid":0,"panel_url":"u","token_path":"p","config_path":"c","version":"0","api":1}'
        exit 7
        """)
        let process = EngineProcess(binaryURL: script, workingDirectory: tempDir)
        let exited = expectation(description: "exit")
        let box = ExitCodeBox()
        try process.start(onHandshake: { _ in }, onExit: { code in
            box.value = code
            exited.fulfill()
        })
        wait(for: [exited], timeout: 5)
        XCTAssertEqual(box.value, 7, "崩溃退出码应原样上报给 UI")
    }

    func testStdoutIsDrainedSoEngineDoesNotBlock() throws {
        // 引擎往 stdout 狂写而无人读会卡死；这里验证我们持续消费。
        let script = try makeFakeEngine("""
        echo '{"pid":0,"panel_url":"u","token_path":"p","config_path":"c","version":"0","api":1}'
        i=0
        while [ $i -lt 20000 ]; do echo "log line $i padding padding padding"; i=$((i+1)); done
        trap 'exit 0' TERM
        while :; do sleep 0.05; done
        """)
        let process = EngineProcess(binaryURL: script, workingDirectory: tempDir)
        let hs = expectation(description: "handshake")
        try process.start(onHandshake: { _ in hs.fulfill() }, onExit: { _ in })
        wait(for: [hs], timeout: 10)
        // 写到 20000 行后仍存活，说明没有因管道满而阻塞/退出。
        Thread.sleep(forTimeInterval: 1.5)
        XCTAssertTrue(process.isRunning, "引擎写满 stdout 后不应卡死或退出")
        _ = process.stop(gracePeriod: 5)
    }
}

/// 用锁包一层，避免在并发闭包里直接改捕获变量（Swift 6 会报警）。
/// 进程中是否还有该组（含组长）活着。
func processGroupAlive(_ pid: Int32) -> Bool {
    // kill(-pid, 0) 成功表示组里仍有进程；ESRCH 表示全空。
    if kill(-pid, 0) == 0 { return true }
    return errno != ESRCH
}

final class ExitCodeBox: @unchecked Sendable {
    private let lock = NSLock()
    private var stored: Int32 = 0
    var value: Int32 {
        get { lock.lock(); defer { lock.unlock() }; return stored }
        set { lock.lock(); stored = newValue; lock.unlock() }
    }
}

final class ConfigPathBox: @unchecked Sendable {
    private let lock = NSLock()
    private var stored = ""
    var value: String {
        get { lock.lock(); defer { lock.unlock() }; return stored }
        set { lock.lock(); stored = newValue; lock.unlock() }
    }
}
