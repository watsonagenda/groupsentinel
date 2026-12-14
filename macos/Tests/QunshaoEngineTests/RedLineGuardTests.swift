import XCTest
@testable import QunshaoEngine

/// 需求 §6 第 5 条：「六条红线回归：无任何私聊入口；外发仅目标群；
/// 面板不展示无关群」——要求「沿用现有测试 + **新增界面层检查**」。
/// 引擎侧测试锁死了服务端行为，这里锁死**壳这一侧**不会引入绕过红线的路径：
/// 壳只能作为引擎 API 的调用方，不自己造外发目的地、不自己读数据文件、
/// 不自己实现业务裁决。
final class RedLineGuardTests: XCTestCase {

    /// 壳的全部出网路径必须是本机面板的 `/api/v1/*`。
    /// 红线 2（外发只允许唯一目标群）意味着壳没有任何理由直连别处；
    /// 一旦出现非面板端点，说明有人在绕开引擎自己发消息。
    func testClientOnlyTargetsLocalPanelAPI() throws {
        let client = try Self.makeClient()
        let paths = client.allReadPaths.map(\.path) + client.allWritePaths.map(\.path)
        XCTAssertFalse(paths.isEmpty, "没抽到任何端点，测试本身失效")
        for path in paths {
            XCTAssertTrue(path.hasPrefix("/api/v1/"), "端点必须挂在 /api/v1/ 下：\(path)")
        }
    }

    /// 握手与令牌不得把密钥写进 URL / 查询参数（会进日志、也可能被发现）。
    func testPanelURLNeverCarriesTokenInQuery() throws {
        let json = """
        {"pid":1,"panel_url":"http://127.0.0.1:8092/","token_path":"data/webui_token",
         "config_path":"/Users/jo/qunshao/config.yaml","version":"0.6.0","api":1}
        """
        let h = try XCTUnwrap(Handshake.parse(line: json))
        let panel = try XCTUnwrap(h.panelBaseURL)
        XCTAssertNil(panel.query, "panel_url 不允许携带查询参数（令牌可能被塞进去）")
        XCTAssertNil(panel.user, "panel_url 不允许携带用户信息")
        XCTAssertNil(panel.password, "panel_url 不允许携带口令")
        XCTAssertNil(panel.fragment, "panel_url 不允许携带片段")
    }

    /// 红线 3（无私聊）+ 需求「Swift 只经 HTTP API 取数」：壳不得直连协议端。
    /// OneBot 只有 ws:// 反向连接一种接入方式，壳一旦出现 ws:// / onebot
    /// 字样，就是在绕过引擎自己收消息——那会让白名单与私聊丢弃失效。
    func testEngineLayerNeverTalksToOneBotDirectly() throws {
        for file in Self.engineSources {
            let src = Self.readSource(file)
            XCTAssertFalse(src.isEmpty, "读不到 \(file)")
            for forbidden in ["ws://", "wss://", "onebot", "OneBot"] {
                XCTAssertFalse(src.contains(forbidden),
                               "\(file) 出现直连协议端的痕迹（\(forbidden)）：壳只能走引擎 HTTP API")
            }
        }
    }

    /// 红线 1 + 需求「UI 是投影，不是数据库」：壳不直接读引擎的 data/ 文件。
    /// 群与卡片必须由服务端按白名单过滤后给出，本地读文件等于复制一份过滤逻辑。
    func testEngineLayerNeverReadsEngineDataFiles() throws {
        for file in Self.engineSources {
            let src = Self.readSource(file)
            XCTAssertFalse(src.isEmpty, "读不到 \(file)")
            for forbidden in ["verdicts.ndjson", "messages.ndjson", "app_state.json",
                              "rules.json"] {
                XCTAssertFalse(src.contains(forbidden),
                               "\(file) 直接读引擎数据文件 \(forbidden)：UI 必须是 API 的投影")
            }
        }
    }

    /// 需求「UI 不得代替用户裁决」+ 红线 5：待定泳道的 `uncertain` 只能
    /// 原样呈现，壳不得自作主张把待定卡片改判成可转发。
    func testUncertainLaneIsPreservedNotSilentlyPromoted() throws {
        // uncertain=true 的卡片即使四字段全空，也必须仍显示拿不准提示。
        let json = """
        {"cards":[{"seq":9,"text":"边界消息","lane":"defer","state":"suggested",
          "importance":2,"uncertain":true,"confidence":0.4}],"lane_counts":{}}
        """
        let resp = try JSONDecoder().decode(CardsResponse.self, from: Data(json.utf8))
        let card = try XCTUnwrap(resp.cards.first)
        XCTAssertEqual(card.lane, .deferred, "服务端说待定就还是待定")
        XCTAssertTrue(card.hasVisibleJudgement, "拿不准时必须显示提示，不许默默归类")
    }

    /// 未知 lane 一律落待定（拿不准的绝不当作可转发）。壳的解码容错
    /// 是红线 5 的第一道拦截。
    func testUnknownLaneFallsBackToDeferred() throws {
        let json = """
        {"cards":[{"seq":10,"text":"未来版本的新泳道","lane":"something_new",
          "state":"pending","importance":3}],"lane_counts":{}}
        """
        let resp = try JSONDecoder().decode(CardsResponse.self, from: Data(json.utf8))
        let card = try XCTUnwrap(resp.cards.first)
        XCTAssertEqual(card.lane, .deferred, "未知 lane 必须落待定，不能当成 forward")
    }

    // MARK: - 帮手

    private static let engineSources = ["Engine/EngineClient.swift",
                                        "Engine/EngineProcess.swift"]

    /// macOS 源码目录。`#filePath` 形如 `<repo>/macos/Tests/QunshaoEngineTests/<file>`，
    /// 连续四次 deletingLastPathComponent 后就是 `<repo>/macos`，源码在其中的 Engine/ 下。
    /// 与 EndpointPathTests 同一套推导，不写死本机绝对路径。
    private static var macosRoot: URL {
        URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent().deletingLastPathComponent()
            .deletingLastPathComponent().deletingLastPathComponent()
    }

    private static func readSource(_ relative: String) -> String {
        (try? String(contentsOf: macosRoot.appendingPathComponent(relative),
                     encoding: .utf8)) ?? ""
    }


    /// 造一个能列举端点但不发请求的 client（握手行自给自足）。
    private static func makeClient() throws -> EngineClient {
        let handshake = try XCTUnwrap(Handshake.parse(line: """
        {"pid":1,"panel_url":"http://127.0.0.1:8092/","token_path":"data/webui_token",
         "config_path":"/tmp/qunshao/config.yaml","version":"0.6.0","api":1}
        """))
        return try EngineClient.from(handshake: handshake)
    }


}
