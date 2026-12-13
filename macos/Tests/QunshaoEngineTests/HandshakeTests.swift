import XCTest
@testable import QunshaoEngine

final class HandshakeTests: XCTestCase {
    func testParsesSingleLineJSON() {
        let line = #"{"pid":123,"panel_url":"http://127.0.0.1:8092/","token_path":"/tmp/q/webui_token","config_path":"/tmp/q/config.yaml","version":"0.6.0","api":1}"#
        let h = Handshake.parse(line: line)
        XCTAssertEqual(h?.pid, 123)
        XCTAssertEqual(h?.panelURL, "http://127.0.0.1:8092/")
        XCTAssertEqual(h?.tokenPath, "/tmp/q/webui_token")
        XCTAssertEqual(h?.api, 1)
        XCTAssertEqual(h?.isSupported, true)
    }

    func testIgnoresNonJSONLogLines() {
        XCTAssertNil(Handshake.parse(line: "管理面板：http://127.0.0.1:8092"))
        XCTAssertNil(Handshake.parse(line: ""))
        XCTAssertNil(Handshake.parse(line: "not json"))
    }

    func testRejectsUnsupportedAPIVersion() {
        let line = #"{"pid":1,"panel_url":"u","token_path":"p","config_path":"c","version":"9","api":2}"#
        XCTAssertEqual(Handshake.parse(line: line)?.isSupported, false)
    }

    func testHandshakeNeverContainsTokenValue() {
        // 握手只给 token_path；这里锁定「字段名」而不是内容，防止有人把令牌塞进 URL。
        let line = #"{"pid":1,"panel_url":"http://127.0.0.1:8092/","token_path":"/tmp/q/webui_token","config_path":"/tmp/q/config.yaml","version":"0.6.0","api":1}"#
        let h = Handshake.parse(line: line)
        XCTAssertEqual(h?.panelURL.contains("token="), false)
        XCTAssertEqual(h?.tokenPath.hasSuffix("webui_token"), true)
    }
}
