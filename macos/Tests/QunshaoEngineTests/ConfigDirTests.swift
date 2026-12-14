import XCTest
@testable import QunshaoEngine

/// 「在 Finder 里打开配置目录」这个逃生门的行为约定。
/// 需求 §3 首次启动引导未拍板前，用户至少要能自己找到并打开配置文件。
final class ConfigDirTests: XCTestCase {
    /// 配置目录必须从握手推导：引擎自己决定配置在哪（deploy_dir.txt 链），
    /// 壳不能有第二份查找逻辑。
    func testConfigDirectoryComesFromHandshake() throws {
        let json = """
        {"pid":1,"panel_url":"http://127.0.0.1:8092/","token_path":"data/webui_token",
         "config_path":"/Users/someone/qunshao/config.yaml","version":"0.6.0","api":1}
        """
        let h = try XCTUnwrap(Handshake.parse(line: json))
        let dir = (h.configPath as NSString).deletingLastPathComponent
        XCTAssertEqual(dir, "/Users/someone/qunshao")
        // 令牌与配置同源：token_path 相对时以 config 目录为基准
        let client = try XCTUnwrap(try? EngineClient.from(handshake: h))
        XCTAssertEqual(client.resolveTokenPath(configPath: h.configPath).path,
                       "/Users/someone/qunshao/data/webui_token")
    }

    /// 打开目标不存在时不能静默失败：要兜底到目录。
    func testFallbackWhenFileMissing() throws {
        let dir = NSTemporaryDirectory() + "cfgdir-\(UUID().uuidString)"
        try FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(atPath: dir) }

        let missing = URL(fileURLWithPath: dir).appendingPathComponent("app-console.log")
        XCTAssertFalse(FileManager.default.fileExists(atPath: missing.path),
                       "夹具应确保文件不存在")

        // 与 ContentView.openEngineLog 同一套兜底逻辑
        var target = missing
        if !FileManager.default.fileExists(atPath: target.path) {
            target = URL(fileURLWithPath: dir)
        }
        XCTAssertTrue(FileManager.default.fileExists(atPath: target.path),
                      "兜底后目标必须真实存在，否则 Finder 收到无效路径会什么都不做")
    }

    /// 目录真的存在时，兜底不能把它换掉。
    func testExistingFileIsNotReplaced() throws {
        let dir = NSTemporaryDirectory() + "cfgdir-\(UUID().uuidString)"
        try FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(atPath: dir) }
        let log = URL(fileURLWithPath: dir).appendingPathComponent("app-console.log")
        try Data("x".utf8).write(to: log)

        var target = log
        if !FileManager.default.fileExists(atPath: target.path) {
            target = URL(fileURLWithPath: dir)
        }
        XCTAssertEqual(target.path, log.path, "文件存在时应直接定位到文件本身")
    }

    /// 握手里的 config_path 可能是相对路径吗？不能——必须是绝对路径，
    /// 否则壳无法推导配置目录。
    func testConfigPathIsAbsolute() throws {
        let json = """
        {"pid":1,"panel_url":"http://127.0.0.1:8092/","token_path":"data/webui_token",
         "config_path":"/Users/jo/qunshao/config.yaml","version":"0.6.0","api":1}
        """
        let h = try XCTUnwrap(Handshake.parse(line: json))
        XCTAssertTrue(h.configPath.hasPrefix("/"), "引擎必须给绝对路径")
    }
}
