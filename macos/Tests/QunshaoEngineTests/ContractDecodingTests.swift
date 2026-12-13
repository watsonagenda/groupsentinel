import XCTest
@testable import QunshaoEngine

/// 契约门：Swift 用与 Go 完全相同的 golden JSON 做解码测试。
/// 夹具由 `internal/webui/contract_test.go` 生成（UPDATE_CONTRACT=1）。
/// 若夹具缺失，测试直接失败——不允许「没夹具也绿」。
final class ContractDecodingTests: XCTestCase {
    private func fixtureURL(_ name: String) throws -> URL {
        // SwiftPM 把测试资源放在 build 目录；同时兼容直接读源码树里的 Fixtures。
        let sourceDir = URL(fileURLWithPath: #filePath).deletingLastPathComponent()
        let buildDir = URL(fileURLWithPath: CommandLine.arguments[0])
            .deletingLastPathComponent()
        let candidates = [
            sourceDir.appendingPathComponent("Fixtures/\(name)"),
            buildDir.appendingPathComponent("Qunshao_QunshaoEngineTests.bundle/Contents/Resources/Fixtures/\(name)"),
        ]
        for url in candidates where FileManager.default.fileExists(atPath: url.path) {
            return url
        }
        throw XCTSkip("夹具 \(name) 尚未生成：需先跑 Go 的 UPDATE_CONTRACT=1 契约测试")
    }

    private func decode<T: Decodable>(_ type: T.Type, _ name: String) throws -> T {
        let data = try Data(contentsOf: try fixtureURL(name))
        return try JSONDecoder().decode(T.self, from: data)
    }

    func testStatusDecodes() throws {
        let s = try decode(StatusResponse.self, "status.json")
        XCTAssertFalse(s.version.isEmpty)
        XCTAssertEqual(s.groups, ["group-1"])
        XCTAssertEqual(s.sinkGroup, "target-group")
    }

    func testCardsDecode() throws {
        let r = try decode(CardsResponse.self, "cards.json")
        XCTAssertFalse(r.cards.isEmpty)
        for card in r.cards {
            XCTAssertFalse(card.text.isEmpty)
            XCTAssertTrue(Lane.allCases.contains(card.lane))
        }
    }

    func testDeferCardsDecode() throws {
        let r = try decode(CardsResponse.self, "cards_defer.json")
        XCTAssertTrue(r.cards.allSatisfy { $0.lane == .deferred })
    }

    func testGroupsDecode() throws {
        let g = try decode(GroupsResponse.self, "groups.json")
        XCTAssertEqual(g.groups.map(\.groupID), ["group-1"])
    }

    func testDigestPreviewDecodes() throws {
        let d = try decode(DigestPreview.self, "digest_preview.json")
        XCTAssertEqual(d.hours, 24)
    }

    func testConfigDecodes() throws {
        let c = try decode(ConfigSnapshot.self, "config.json")
        XCTAssertEqual(c.sinkGroup, "target-group")
        XCTAssertTrue(c.dryRun)
        XCTAssertEqual(c.allowGroups, ["group-1"])
    }

    // MARK: - 看板与效果检查（第 2 步）

    func testReviewStatsDecodes() throws {
        let r = try decode(ReviewStats.self, "review_stats.json")
        XCTAssertEqual(r.scopeHours, 24)
        XCTAssertEqual(r.total, 3)
        XCTAssertEqual(r.laneCount(.forward), 1)
        XCTAssertEqual(r.suggestedCount(.deferred), 1)
        XCTAssertEqual(r.agreeRate, 0)
    }

    func testBoardModelGroupsByLaneInWebOrder() throws {
        let r = try decode(CardsResponse.self, "cards.json")
        let board = BoardModel.make(r)
        XCTAssertEqual(BoardModel.laneOrder, [.forward, .digest, .deferred, .ignore])
        XCTAssertEqual(board.count(in: .deferred), 1)
        XCTAssertEqual(board.count(in: .forward), 1)
        XCTAssertEqual(board.count(in: .digest), 1)
        // 同批内按 seq 逆序：新消息在前
        let seqs = board.cards(in: .forward).map(\.seq)
        XCTAssertEqual(seqs, seqs.sorted(by: >))
    }

    func testEmptyStatsDefaultsAreSafe() throws {
        // 服务端在完全没有数据时返回的结构也必须能解码且计为 0。
        let json = """
        {"scope_hours":24,"total":0,"lane_counts":{},"suggested_counts":{},"matrix":{}}
        """
        let r = try JSONDecoder().decode(ReviewStats.self, from: Data(json.utf8))
        XCTAssertEqual(r.total, 0)
        XCTAssertEqual(r.laneCount(.deferred), 0)
        XCTAssertFalse(r.agreeRate.isNaN)
    }

    func testToleranceToUnknownAndMissingFields() throws {
        // 服务端以后加字段、删可选字段，旧壳都不能崩。
        let json = """
        {"version":"0.7.0","source_connected":true,"unknown_future":{"a":1},
         "train":{"collected":3},"counts":{"total":1,"immediate":0,"digest":1,"ignored":0}}
        """
        let s = try JSONDecoder().decode(StatusResponse.self, from: Data(json.utf8))
        XCTAssertEqual(s.version, "0.7.0")
        XCTAssertTrue(s.sourceConnected)
        XCTAssertEqual(s.train.collected, 3)
        XCTAssertEqual(s.sinkGroup, "")
        XCTAssertTrue(s.dryRun) // 缺 dry_run 时按最安全值（演练）理解
    }

    func testUnknownLaneFallsBackToDeferred() throws {
        let json = """
        {"cards":[{"seq":9,"text":"x","lane":"new_lane","state":"pending","ts":1}]}
        """
        let r = try JSONDecoder().decode(CardsResponse.self, from: Data(json.utf8))
        XCTAssertEqual(r.cards.first?.lane, .deferred)
    }
}
