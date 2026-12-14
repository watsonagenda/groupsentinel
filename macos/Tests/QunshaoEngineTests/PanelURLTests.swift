import XCTest
#if canImport(QunshaoEngine)
import QunshaoEngine
#endif

/// 握手里的 `panel_url` 总是以 `/` 结尾（引擎 `PanelURL()` 拼死一个尾斜杠）。
/// 早期实现用 `appendingPathComponent` 拼出了 `//api/v1/...`，Go 的
/// `http.ServeMux` 会把它当成需要清理的路径并回 301，最终表现为 401。
@available(macOS 13, *)
final class PanelURLTests: XCTestCase {
    /// 引擎实际吐出的握手：`panel_url` 带尾斜杠，`token_path` 是相对路径。
    func testHandshakeWithTrailingSlashBuildsSingleSlashPath() throws {
        let json = """
        {"pid":1,"panel_url":"http://127.0.0.1:8092/","token_path":"data/webui_token",
         "config_path":"/Users/jo/qunshao/config.yaml","version":"0.6.0","api":1}
        """
        let h = try XCTUnwrap(Handshake.parse(line: json))

        let url = try XCTUnwrap(EngineClient.endpointURL(panelURL: h.panelBaseURL(), path: "/api/v1/status"))
        XCTAssertEqual(url.path, "/api/v1/status", "不能出现 //api/v1/...：会触发 ServeMux 的 301 清理")
        XCTAssertEqual(url.host, "127.0.0.1")
        XCTAssertEqual(url.absoluteString, "http://127.0.0.1:8092/api/v1/status")
    }

    /// 没有尾斜杠时也必须一致：规范化只做「去掉多余的尾斜杠」。
    func testHandshakeWithoutTrailingSlash() throws {
        let url = try XCTUnwrap(EngineClient.endpointURL(panelURL: URL(string: "http://127.0.0.1:8092"), path: "/api/v1/train"))
        XCTAssertEqual(url.absoluteString, "http://127.0.0.1:8092/api/v1/train")
    }

    /// 查询参数不能被规范化吃掉。
    func testQueryItemsSurviveNormalization() throws {
        let url = try XCTUnwrap(EngineClient.endpointURL(
            panelURL: URL(string: "http://127.0.0.1:8092/"),
            path: "/api/v1/cards",
            query: [URLQueryItem(name: "hours", value: "24"), URLQueryItem(name: "lane", value: "defer")]
        ))
        XCTAssertEqual(url.path, "/api/v1/cards")
        XCTAssertEqual(url.query, "hours=24&lane=defer")
    }
}

#endif
