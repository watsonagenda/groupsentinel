import XCTest
@testable import QunshaoEngine

/// 握手里的 `panel_url` 总是以 `/` 结尾（引擎 `PanelURL()` 拼死一个尾斜杠）。
/// 早期实现用 `appendingPathComponent` 拼出了 `//api/v1/...`，Go 的
/// `http.ServeMux` 会把它当成需要清理的路径并回 301，URLSession 跟随
/// 重定向后表现为 401，训练/分析/机制/助理四屏全部不可用。
final class PanelURLTests: XCTestCase {
    private func endpoint(_ panel: String, _ path: String) -> URL {
        EngineClient.endpointURL(panelURL: URL(string: panel)!, path: path)
    }

    /// 引擎实际吐出的握手：`panel_url` 带尾斜杠，`token_path` 是相对路径。
    func testHandshakeWithTrailingSlashBuildsSingleSlashPath() throws {
        let json = """
        {"pid":1,"panel_url":"http://127.0.0.1:8092/","token_path":"data/webui_token",
         "config_path":"/Users/jo/qunshao/config.yaml","version":"0.6.0","api":1}
        """
        let h = try XCTUnwrap(Handshake.parse(line: json))
        let panel = try XCTUnwrap(h.panelBaseURL)

        let url = EngineClient.endpointURL(panelURL: panel, path: "/api/v1/status")
        XCTAssertEqual(url.path, "/api/v1/status", "不能出现 //api/v1/...：会触发 ServeMux 的 301 清理")
        XCTAssertEqual(url.host, "127.0.0.1")
        XCTAssertEqual(url.absoluteString, "http://127.0.0.1:8092/api/v1/status")
    }

    /// 没有尾斜杠时也必须一致：规范化只去掉多余的尾斜杠。
    func testHandshakeWithoutTrailingSlash() throws {
        XCTAssertEqual(endpoint("http://127.0.0.1:8092", "/api/v1/train").absoluteString,
                       "http://127.0.0.1:8092/api/v1/train")
    }

    /// 查询参数不能被规范化吃掉。
    func testQueryItemsSurviveNormalization() throws {
        let url = EngineClient.endpointURL(
            panelURL: URL(string: "http://127.0.0.1:8092/")!,
            path: "/api/v1/cards",
            query: [URLQueryItem(name: "hours", value: "24"), URLQueryItem(name: "lane", value: "defer")]
        )
        XCTAssertEqual(url.path, "/api/v1/cards")
        XCTAssertEqual(url.query, "hours=24&lane=defer")
    }

    /// 嵌套路径（带 id 的分析采纳）同样只保留一个斜杠。
    func testNestedPath() throws {
        XCTAssertEqual(endpoint("http://127.0.0.1:8092/", "/api/v1/analysis/a/b/accept").path,
                       "/api/v1/analysis/a/b/accept")
    }

    /// 写操作路径（urlFor）与读操作路径（get）必须走同一份实现。
    func testWritePathsUseTheSameNormalization() throws {
        for path in ["/api/v1/train/start", "/api/v1/train/stop", "/api/v1/rules/replay",
                     "/api/v1/assistant/draft", "/api/v1/reviews/confirm-auto"] {
            XCTAssertEqual(endpoint("http://127.0.0.1:8092/", path).absoluteString,
                           "http://127.0.0.1:8092\(path)", path)
        }
    }

    /// 子路径前缀（反向代理把面板挂在 /qs/ 下）不能被尾斜杠清理误删。
    func testSubPathPrefixIsPreserved() throws {
        XCTAssertEqual(endpoint("http://127.0.0.1:8092/qs/", "/api/v1/status").absoluteString,
                       "http://127.0.0.1:8092/qs/api/v1/status")
    }

    /// localhost 与 127.0.0.1 都要成立（hostCheck 两种都放行）。
    func testLocalhostHost() throws {
        XCTAssertEqual(endpoint("http://localhost:8092/", "/api/v1/rules").absoluteString,
                       "http://localhost:8092/api/v1/rules")
    }
}
