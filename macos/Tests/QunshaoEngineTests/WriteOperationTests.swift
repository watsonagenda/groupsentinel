import XCTest
@testable import QunshaoEngine

/// 第 3 步：写操作的回执解码与错误语义。
/// 这些不碰网络，只锁定「服务端 JSON → Swift 模型」的契约。
final class WriteOperationTests: XCTestCase {
    private func decode<T: Decodable>(_ type: T.Type, _ json: String) throws -> T {
        try JSONDecoder().decode(T.self, from: Data(json.utf8))
    }

    // MARK: - 回执

    func testReviewAckDecodes() throws {
        let a = try decode(ReviewAck.self, #"{"ok":true,"seq":42,"lane":"forward"}"#)
        XCTAssertEqual(a.seq, 42)
        XCTAssertEqual(a.lane, "forward")
        XCTAssertTrue(a.ok)
    }

    func testBulkAckDecodes() throws {
        let b = try decode(BulkAck.self, #"{"updated":3,"skipped":7}"#)
        XCTAssertEqual(b.updated, 3)
        XCTAssertEqual(b.skipped, 7)
    }

    func testProfileRespDecodes() throws {
        let p = try decode(ProfileResp.self, #"{"profile":"只关心截止时间"}"#)
        XCTAssertEqual(p.profile, "只关心截止时间")
    }

    func testConfigSaveAckDecodes() throws {
        let json = """
        {"saved":true,"restart_required":true,
         "notice":"目标群已更换：已自动切回演练模式",
         "config":{"allow_groups":["g1"],"sink_group":"g2","dry_run":true}}
        """
        let a = try decode(ConfigSaveAck.self, json)
        XCTAssertTrue(a.saved)
        XCTAssertTrue(a.restartRequired)
        XCTAssertTrue(a.notice.contains("演练模式"))
        XCTAssertEqual(a.config?.sinkGroup, "g2")
        XCTAssertTrue(a.config?.dryRun ?? false)
    }

    func testConfigSnapshotIncludesTrainAndOverridesPath() throws {
        let json = """
        {"allow_groups":["g1"],"sink_group":"g2","dry_run":true,
         "train":{"target_count":400,"target_hours":168,"max_count":0,"min_confirmed":30},
         "overrides_path":"/qunshao-test/config.overrides.yaml"}
        """
        let c = try decode(ConfigSnapshot.self, json)
        XCTAssertEqual(c.train.targetCount, 400)
        XCTAssertEqual(c.train.targetHours, 168)
        XCTAssertEqual(c.train.maxCount, 0)
        XCTAssertEqual(c.train.minConfirmed, 30)
        XCTAssertEqual(c.overridesPath, "/qunshao-test/config.overrides.yaml")
    }

    // MARK: - 二次确认（不许 UI 自己判断）

    func testConfirmationCodesParseFromServerError() throws {
        let sink = try decode(ServerConfigError.self, #"{"error":"更换唯一目标群需要二次确认","code":"confirm_sink_change"}"#)
        XCTAssertEqual(sink.code, .confirmSinkChange)

        let dry = try decode(ServerConfigError.self, #"{"error":"关闭演练模式需要二次确认","code":"confirm_disable_dry_run"}"#)
        XCTAssertEqual(dry.code, .confirmDisableDryRun)
    }

    func testPlainServerErrorHasNoCode() throws {
        let e = try decode(ServerConfigError.self, #"{"error":"lane 只能是 forward / digest / ignore / defer"}"#)
        XCTAssertNil(e.code, "普通错误不应产生确认码，不能被 UI 当成可放行的确认")
    }

    func testConfigPutRequestEncodesOnlyConfirmFlagsAndFields() throws {
        var req = ConfigPutRequest()
        req.dryRun = false
        req.confirmDisableDryRun = true
        let data = try JSONEncoder().encode(req)
        let obj = try JSONSerialization.jsonObject(with: data) as! [String: Any]
        // 只提交 dry_run，且确认位原样透传
        XCTAssertEqual(obj["dry_run"] as? Bool, false)
        XCTAssertEqual(obj["confirm_disable_dry_run"] as? Bool, true)
        XCTAssertNil(obj["sink_group"], "没改的字段不应出现在请求体里")
        XCTAssertNil(obj["allow_groups"])
    }

    func testLaneRawValuesMatchServer() {
        // rawValue 必须与服务端字符串一致（defer 是 Swift 关键字）
        XCTAssertEqual(Lane.forward.rawValue, "forward")
        XCTAssertEqual(Lane.digest.rawValue, "digest")
        XCTAssertEqual(Lane.deferred.rawValue, "defer")
        XCTAssertEqual(Lane.ignore.rawValue, "ignore")
    }
}
