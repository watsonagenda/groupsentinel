import XCTest
@testable import QunshaoEngine

/// 客户端请求的每个 method+path 都必须能在引擎 `routes()` 里找到。
/// 曾经 `getCards` 请求一个引擎没有注册的路径，看板于是永远 404，而
/// `BoardView` 的空状态会把 404 伪装成「这个范围里没有卡片」。
/// 这里不写死路由清单——从 `internal/webui/server.go` 现场抽取，引擎一改路由，
/// 这份测试立刻失败，不会跟着一起腐烂。
final class EndpointPathTests: XCTestCase {
    private var registeredRoutes: Set<String> = []
    private var registeredMethodsByRoute: [String: Set<String>] = [:]
    private var cardsRoute: String = ""

    override func setUp() {
        super.setUp()
        let extracted = Self.extractRoutes()
        registeredRoutes = extracted.routes
        registeredMethodsByRoute = extracted.methodsByRoute
        cardsRoute = extracted.cards
        XCTAssertFalse(registeredRoutes.isEmpty,
                       "没能从 internal/webui/server.go 抽到路由，测试本身失效")
        XCTAssertFalse(cardsRoute.isEmpty,
                       "没能抽到 handleMessages 的路由，测试本身失效")
    }

    /// 从引擎源码现场抽取路由，而不是写死清单——引擎一改路由，这里立刻失败。
    /// 与本地 /tmp 验证程序用的是同一套解析规则。
    private static func extractRoutes() -> (routes: Set<String>, methodsByRoute: [String: Set<String>], cards: String) {
        let here = URL(fileURLWithPath: #filePath)
        let repoRoot = here.deletingLastPathComponent().deletingLastPathComponent()
            .deletingLastPathComponent().deletingLastPathComponent()
        let serverGo = repoRoot.appendingPathComponent("internal/webui/server.go")

        guard let src = try? String(contentsOf: serverGo, encoding: .utf8) else {
            return (Set<String>(), [:], "")
        }

        var routes = Set<String>()
        var methodsByRoute = [String: Set<String>]()
        var cards = ""
        for line in src.components(separatedBy: "\n") {
            let parts = line.components(separatedBy: "\"")
            guard parts.count >= 2 else { continue }
            let head = parts[1]
            guard let sp = head.firstIndex(of: " ") else { continue }
            let method = String(head[..<sp])
            let path = String(head[head.index(after: sp)...])
            guard ["GET", "POST", "PUT", "DELETE"].contains(method),
                  path.hasPrefix("/api/v1/") else { continue }
            routes.insert(path)
            methodsByRoute[path, default: []].insert(method)
            if line.contains("s.api(s.handleMessages)") { cards = path }
        }
        return (routes, methodsByRoute, cards)
    }

    private func requireRegistered(_ path: String, _ method: String,
                                   file: StaticString = #filePath, line: UInt = #line) {
        XCTAssertTrue(registeredMethodsByRoute[path]?.contains(method) == true,
                      "\(method) \(path) 未按该 HTTP 方法注册：客户端会拿到 404，UI 可能把它显示成空状态",
                      file: file, line: line)
    }

    /// 看板取卡路径必须正好是引擎注册的那一条。
    func testCardsPathIsTheRegisteredOne() throws {
        requireRegistered(EngineClient.cardsPath, "GET")
        XCTAssertEqual(EngineClient.cardsPath, cardsRoute,
                       "getCards 的路径必须与 handleMessages 的路由一致")

        let client = EngineClient(panelURL: URL(string: "http://127.0.0.1:8092/")!,
                                  tokenPath: "/tmp/nonexistent-webui-token")
        XCTAssertEqual(client.cardsURL(hours: 24).path, cardsRoute)
        // 不数段数：直接钉住形态，段数会随 URL 细节变化而误判。
        XCTAssertEqual(client.cardsURL(hours: 24).pathComponents.first, "/", "pathComponents 含根")
        // 末段从引擎路由自身推导，不写死字面量。
        let expectedLast = (cardsRoute as NSString).lastPathComponent
        XCTAssertEqual(client.cardsURL(hours: 24).lastPathComponent, expectedLast,
                       "末段必须与引擎路由的末段一致")
    }

    func testReadPathsAreRegistered() throws {
        let client = EngineClient(panelURL: URL(string: "http://127.0.0.1:8092/")!,
                                  tokenPath: "/tmp/nonexistent-webui-token")
        for (method, path) in client.allReadPaths { requireRegistered(path, method) }
    }

    func testWritePathsAreRegistered() throws {
        let client = EngineClient(panelURL: URL(string: "http://127.0.0.1:8092/")!,
                                  tokenPath: "/tmp/nonexistent-webui-token")
        for (method, path) in client.allWritePaths {
            if path.contains("{id}") { continue } // 动态 id 段，前缀已在清单中
            requireRegistered(path, method)
        }
    }

    /// 待定泳道必须走看板同一条路由 + lane=defer，而不是遗留的 pending 端点。
    func testDeferLaneUsesTheCardsRoute() throws {
        let client = EngineClient(panelURL: URL(string: "http://127.0.0.1:8092/")!,
                                  tokenPath: "/tmp/nonexistent-webui-token")
        let url = client.cardsURL(lane: .deferred)
        requireRegistered(url.path, "GET")
        XCTAssertEqual(url.path, cardsRoute)
        XCTAssertEqual(url.query, "lane=defer")
    }
}
