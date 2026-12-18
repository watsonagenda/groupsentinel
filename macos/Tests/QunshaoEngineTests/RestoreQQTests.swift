import XCTest
import Darwin
@testable import QunshaoEngine

/// 还原 QQ 必须直接调用受控引擎命令：不经过 shell，也不新增其他能力。
final class RestoreQQTests: XCTestCase {
    private var tempDir: URL!

    override func setUpWithError() throws {
        tempDir = FileManager.default.temporaryDirectory
            .appendingPathComponent("qunshao-restore-test-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: tempDir, withIntermediateDirectories: true)
    }

    override func tearDownWithError() throws {
        try? FileManager.default.removeItem(at: tempDir)
    }

    private func makeFakeEngine(_ body: String) throws -> URL {
        let url = tempDir.appendingPathComponent("fake-engine")
        try ("#!/bin/sh\n" + body).write(to: url, atomically: true, encoding: .utf8)
        try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: url.path)
        return url
    }

    func testRestoreRunsControlledCommandAndReturnsEngineOutput() async throws {
        let argsFile = tempDir.appendingPathComponent("args.txt")
        try "".write(to: argsFile, atomically: true, encoding: .utf8)
        let script = try makeFakeEngine(#"""
        printf '%s\n' "$*" >> "\#(argsFile.path)"
        echo "QQ 入口已还原，消息引擎文件已删除"
        """#)

        let action = try XCTUnwrap(
            RestoreQQAction(binaryURL: script, workingDirectory: tempDir)
        )
        let output = try await action.run()
        XCTAssertEqual(output, "QQ 入口已还原，消息引擎文件已删除")
        XCTAssertEqual((try String(contentsOf: argsFile, encoding: .utf8)).trimmingCharacters(in: .whitespacesAndNewlines),
                       "msgengine-restore")
    }

    func testRestoreSurfacesEngineErrorText() async throws {
        let script = try makeFakeEngine("echo 引擎还原失败 >&2; exit 1")
        let action = try XCTUnwrap(
            RestoreQQAction(binaryURL: script, workingDirectory: tempDir)
        )
        do {
            _ = try await action.run()
            XCTFail("非零退出必须抛错")
        } catch let error as RestoreQQError {
            XCTAssertEqual(error.localizedDescription, "引擎还原失败")
        }
    }

    func testRestoreDrainsLargeStdoutAndStderrConcurrently() async throws {
        let script = try makeFakeEngine(#"""
        python3 -c 'import sys; sys.stdout.write("o" * 200000)' &
        stdout_pid=$!
        python3 -c 'import sys; sys.stderr.write("e" * 200000)' &
        stderr_pid=$!
        wait "$stdout_pid"
        wait "$stderr_pid"
        """#)
        let action = try XCTUnwrap(
            RestoreQQAction(binaryURL: script, workingDirectory: tempDir, timeout: 3)
        )

        let output = try await action.run()
        XCTAssertEqual(output.utf8.count, 200_000)
    }

    func testHungRestoreIsTerminatedAtTimeout() async throws {
        let pidFile = tempDir.appendingPathComponent("pid.txt")
        let script = try makeFakeEngine(#"""
        trap '' TERM
        printf '%s\n' "$$" > "\#(pidFile.path)"
        echo restore-start
        while :; do sleep 0.05; done
        """#)
        let action = try XCTUnwrap(
            RestoreQQAction(binaryURL: script, workingDirectory: tempDir, timeout: 0.2)
        )

        // If the action regresses and never honors its timeout, kill the child so
        // the test fails instead of hanging the whole CI job.
        let guardian = Task {
            do {
                try await Task.sleep(nanoseconds: 3_000_000_000)
            } catch {
                return
            }
            if let raw = try? String(contentsOf: pidFile, encoding: .utf8),
               let pid = Int32(raw.trimmingCharacters(in: .whitespacesAndNewlines)) {
                kill(pid, SIGKILL)
            }
        }
        defer { guardian.cancel() }

        do {
            _ = try await action.run()
            XCTFail("阻塞命令必须超时")
        } catch let error as RestoreQQError {
            XCTAssertEqual(error.localizedDescription, "还原 QQ 超时")
        }

        let pid = try Int32(
            String(contentsOf: pidFile, encoding: .utf8)
                .trimmingCharacters(in: .whitespacesAndNewlines)
        )!
        let terminated = try await waitForRestoreProcessExit(seconds: 3) {
            !restoreProcessAlive(pid)
        }
        XCTAssertTrue(terminated, "SIGKILL 后不得留下进程")
    }

    func testNonFileWorkingDirectoryIsRejected() throws {
        let invalid = try XCTUnwrap(URL(string: "https://example.invalid"))
        XCTAssertNil(RestoreQQAction(binaryURL: tempDir, workingDirectory: invalid))
    }

    func testNonFileBinaryURLIsRejected() throws {
        let invalid = try XCTUnwrap(URL(string: "https://example.invalid/fake-engine"))
        XCTAssertNil(RestoreQQAction(binaryURL: invalid, workingDirectory: tempDir))
    }

    func testRootURLIsAcceptedBecauseProcessNeedsAWorkingDirectory() throws {
        XCTAssertNotNil(RestoreQQAction(binaryURL: tempDir, workingDirectory: URL(fileURLWithPath: "/")))
    }
}

private func waitForRestoreProcessExit(
    seconds: TimeInterval,
    _ condition: @escaping @Sendable () -> Bool
) async throws -> Bool {
    let deadline = Date().addingTimeInterval(seconds)
    while Date() < deadline {
        if condition() { return true }
        try await Task.sleep(nanoseconds: 50_000_000)
    }
    return condition()
}

private func restoreProcessAlive(_ pid: Int32) -> Bool {
    kill(pid, 0) == 0 || errno == EPERM
}
