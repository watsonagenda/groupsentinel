import XCTest
import Darwin
@testable import QunshaoEngine

/// 消息引擎生命周期命令只允许固定动作：直接执行打包引擎，不经过 shell。
final class MessageEngineCommandTests: XCTestCase {
    private var tempDir: URL!

    override func setUpWithError() throws {
        tempDir = FileManager.default.temporaryDirectory
            .appendingPathComponent("qunshao-msgengine-command-test-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: tempDir, withIntermediateDirectories: true)
    }

    override func tearDownWithError() throws {
        try? FileManager.default.removeItem(at: tempDir)
    }

    private func makeFakeEngine(_ body: String, in directory: URL? = nil) throws -> URL {
        let url = (directory ?? tempDir).appendingPathComponent("fake-engine")
        try ("#!/bin/sh\n" + body).write(to: url, atomically: true, encoding: .utf8)
        try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: url.path)
        return url
    }

    private func lines(at url: URL) throws -> [String] {
        try String(contentsOf: url, encoding: .utf8)
            .split(whereSeparator: { $0.isNewline })
            .map(String.init)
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

    private final class OutputBox: @unchecked Sendable {
        private let lock = NSLock()
        private var stored = ""
        var value: String {
            get { lock.lock(); defer { lock.unlock() }; return stored }
            set { lock.lock(); stored = newValue; lock.unlock() }
        }
    }

    private func withTimeout(seconds: TimeInterval, _ body: @escaping @Sendable () async throws -> Void) async throws {
        try await withThrowingTaskGroup(of: Void.self) { group in
            group.addTask { try await body() }
            group.addTask {
                try await Task.sleep(nanoseconds: UInt64(seconds * 1_000_000_000))
                throw TimeoutError()
            }
            try await group.next()
            group.cancelAll()
        }
    }

    private struct TimeoutError: LocalizedError {
        var errorDescription: String? { "命令在测试超时内没有退出" }
    }

    private func waitUntil(seconds: TimeInterval, _ condition: @escaping @Sendable () -> Bool) async throws -> Bool {
        try await waitUntilGlobal(seconds: seconds, condition)
    }

    func testActionTypeOnlyAllowsStatusAndInstall() {
        let actions: [MessageEngineCommand.Action] = [.status, .install]

        for action in actions {
            switch action {
            case .status, .install:
                break
            }
        }
        XCTAssertEqual(actions.count, 2)
    }

    func testStatusRunsFixedCommandAndDecodesState() async throws {
        let script = try makeFakeEngine(#"""
        printf '%s\n' "$#" "$@" > "${0%/*}/args.txt"
        printf '%s\n' '{"schema":1,"version":"4.18.42-qs.0","installed":true,"restorable":true}'
        """#)
        let argsFile = script.deletingLastPathComponent().appendingPathComponent("args.txt")

        let command = try XCTUnwrap(
            MessageEngineCommand(binaryURL: script, workingDirectory: tempDir)
        )
        let action: MessageEngineCommand.Action = .status
        let output = try await command.run(action)
        let status = try JSONDecoder().decode(
            MessageEngineCommand.Status.self,
            from: Data(output.utf8)
        )

        XCTAssertEqual(status.version, "4.18.42-qs.0")
        XCTAssertTrue(status.installed)
        XCTAssertTrue(status.restorable)
        XCTAssertEqual(try lines(at: argsFile), ["1", "msgengine-status"])
    }

    func testUninstalledStatusWithoutVersionStillDecodes() async throws {
        let script = try makeFakeEngine(#"printf '%s\n' '{"schema":1,"installed":false,"restorable":false}'"#)
        let command = try XCTUnwrap(
            MessageEngineCommand(binaryURL: script, workingDirectory: tempDir)
        )

        let output = try await command.run(.status)
        let status = try JSONDecoder().decode(
            MessageEngineCommand.Status.self,
            from: Data(output.utf8)
        )

        XCTAssertFalse(status.installed)
        XCTAssertFalse(status.restorable)
    }

    func testSilentStatusCommandDoesNotBlock() async throws {
        let script = try makeFakeEngine(#"exit 0"#)
        let command = try XCTUnwrap(
            MessageEngineCommand(binaryURL: script, workingDirectory: tempDir)
        )

        let box = OutputBox()
        try await withTimeout(seconds: 5) {
            box.value = try await command.run(.status)
        }
        XCTAssertEqual(box.value, "")
    }

    func testStatusDrainsLargeStdoutAndStderrConcurrently() async throws {
        let script = try makeFakeEngine(#"""
        python3 -c 'import sys; sys.stdout.write("o" * 200000)' &
        stdout_pid=$!
        python3 -c 'import sys; sys.stderr.write("e" * 200000)' &
        stderr_pid=$!
        trap 'kill "$stdout_pid" "$stderr_pid" 2>/dev/null' TERM
        wait "$stdout_pid"
        wait "$stderr_pid"
        """#)
        let command = try XCTUnwrap(
            MessageEngineCommand(binaryURL: script, workingDirectory: tempDir, timeout: 3)
        )

        let output = try await command.run(.status)

        XCTAssertEqual(output.utf8.count, 200_000)
    }

    func testHungStatusCommandIsTerminatedAtTimeout() async throws {
        let pidFile = tempDir.appendingPathComponent("pid.txt")
        let script = try makeFakeEngine(#"""
        trap '' TERM
        printf '%s\n' "$$" > "\#(pidFile.path)"
        echo status-start
        while :; do sleep 0.05; done
        """#)
        let command = try XCTUnwrap(
            MessageEngineCommand(
                binaryURL: script,
                workingDirectory: tempDir,
                timeout: 0.2
            )
        )

        do {
            _ = try await command.run(.status)
            XCTFail("阻塞命令必须超时")
        } catch let error as MessageEngineCommandError {
            XCTAssertEqual(error.localizedDescription, "消息引擎命令超时")
        }

        let pid = try Int32(
            String(contentsOf: pidFile, encoding: .utf8)
                .trimmingCharacters(in: .whitespacesAndNewlines)
        )!
        let terminated = try await waitUntil(seconds: 3) { !isProcessAlive(pid) }
        XCTAssertTrue(terminated, "SIGKILL 后不得留下进程")
    }

    func testCancelledStatusCommandIsTerminatedWithKill() async throws {
        let pidFile = tempDir.appendingPathComponent("cancelled-pid.txt")
        let script = try makeFakeEngine(#"""
        trap '' TERM
        printf '%s\n' "$$" > "\#(pidFile.path)"
        echo status-start
        while :; do sleep 0.05; done
        """#)
        let command = try XCTUnwrap(
            MessageEngineCommand(binaryURL: script, workingDirectory: tempDir)
        )

        let task = Task { try await command.run(.status) }
        let started = try await waitUntil(seconds: 3) {
            guard let raw = try? String(contentsOf: pidFile, encoding: .utf8) else {
                return false
            }
            return !raw.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        }
        XCTAssertTrue(started, "命令应在取消前启动")
        let pid = try Int32(
            String(contentsOf: pidFile, encoding: .utf8)
                .trimmingCharacters(in: .whitespacesAndNewlines)
        )!
        defer {
            if isProcessAlive(pid) {
                kill(pid, SIGKILL)
            }
        }

        task.cancel()
        let box = OutputBox()
        try await withTimeout(seconds: 4) {
            do {
                box.value = try await task.value
            } catch is CancellationError {
                box.value = "cancelled"
            } catch {
                box.value = "unexpected"
            }
        }
        XCTAssertEqual(box.value, "cancelled")
        let terminated = try await waitUntil(seconds: 3) { !isProcessAlive(pid) }
        XCTAssertTrue(terminated, "任务取消后 SIGKILL 不得留下进程")
    }

    func testInstallPassesFixedConfigArgumentAndSurfacesErrorText() async throws {
        let script = try makeFakeEngine(#"""
        printf '%s\n' "$#" "$@" > "${0%/*}/args.txt"
        printf '%s\n' "$(pwd -P)" > "${0%/*}/cwd.txt"
        printf '%s\n' '安装失败：缺少有效访问令牌' >&2
        exit 1
        """#)
        let argsFile = script.deletingLastPathComponent().appendingPathComponent("args.txt")
        let cwdFile = script.deletingLastPathComponent().appendingPathComponent("cwd.txt")
        let command = try XCTUnwrap(
            MessageEngineCommand(binaryURL: script, workingDirectory: tempDir)
        )

        do {
            _ = try await command.run(.install)
            XCTFail("非零退出必须抛错")
        } catch {
            XCTAssertEqual(error.localizedDescription, "安装失败：缺少有效访问令牌")
        }

        XCTAssertEqual(
            try lines(at: argsFile),
            ["3", "msgengine-install", "-c", "config.yaml"]
        )
        XCTAssertEqual(
            try fileIdentity(
                at: try String(contentsOf: cwdFile, encoding: .utf8)
                    .trimmingCharacters(in: .whitespacesAndNewlines)
            ),
            try fileIdentity(at: tempDir.path)
        )
    }

    func testNonFileURLsAreRejected() throws {
        let script = try makeFakeEngine("exit 0")
        let invalid = try XCTUnwrap(URL(string: "https://example.invalid/qunshao-engine"))

        XCTAssertNil(MessageEngineCommand(binaryURL: invalid, workingDirectory: tempDir))
        XCTAssertNil(MessageEngineCommand(binaryURL: script, workingDirectory: invalid))
        XCTAssertNil(MessageEngineCommand(binaryURL: nil, workingDirectory: tempDir))
    }

    func testEmptyWorkingDirectoryIsRejected() throws {
        let script = try makeFakeEngine("exit 0")
        let empty = try XCTUnwrap(URL(string: "file:"))
        XCTAssertTrue(empty.isFileURL)
        XCTAssertTrue(empty.path.isEmpty)

        XCTAssertNil(MessageEngineCommand(binaryURL: script, workingDirectory: empty))
    }

    func testExecutablePathWithShellMetacharactersIsRunDirectly() async throws {
        let directory = tempDir.appendingPathComponent("fake $HOME; engine")
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        let script = try makeFakeEngine(#"printf '%s\n' direct-ok"#, in: directory)
        let command = try XCTUnwrap(
            MessageEngineCommand(binaryURL: script, workingDirectory: tempDir)
        )

        let output = try await command.run(.status)

        XCTAssertEqual(output, "direct-ok")
    }
}

private func waitUntilGlobal(seconds: TimeInterval, _ condition: @escaping @Sendable () -> Bool) async throws -> Bool {
    let deadline = Date().addingTimeInterval(seconds)
    while Date() < deadline {
        if condition() { return true }
        try await Task.sleep(nanoseconds: 50_000_000)
    }
    return condition()
}

private func isProcessAlive(_ pid: Int32) -> Bool {
    kill(pid, 0) == 0 || errno == EPERM
}
