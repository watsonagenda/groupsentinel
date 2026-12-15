import XCTest
@testable import QunshaoEngine

final class SetupGuidanceTests: XCTestCase {
    private func status(sinkGroup: String, groups: [String]) -> StatusResponse {
        let escaped = groups.map { value in
            "\"" + value
                .replacingOccurrences(of: "\\", with: "\\\\")
                .replacingOccurrences(of: "\"", with: "\\\"") + "\""
        }
        let body = """
        {"version":"0.6.0","uptime_seconds":1,"source_connected":false,"dropped":0,
         "dry_run":true,"sink_group":"\(sinkGroup)","groups":[\(escaped.joined(separator: ","))],
         "counts":{"total":0,"immediate":0,"digest":0,"ignored":0},"pending":0,
         "llm_provider":"off","llm_model":null,"webui_host":"127.0.0.1",
         "webui_port":8092,"train":{"collected":0},"profile":""}
        """
        return try! JSONDecoder().decode(StatusResponse.self, from: Data(body.utf8))
    }

    func testTemplateStatusMarksAllRequiredItemsMissing() {
        let guidance = SetupGuidance(status: status(
            sinkGroup: "REPLACE_WITH_SINK_GROUP",
            groups: ["REPLACE_WITH_GROUP_ID"]
        ))

        XCTAssertFalse(guidance.isComplete)
        XCTAssertEqual(guidance.missing, [.accessToken, .allowGroups, .sinkGroup])
        XCTAssertEqual(guidance.detail, "还缺：协议端访问令牌、监控群白名单、唯一目标群")
    }

    func testFilledStatusHasNoBanner() {
        let guidance = SetupGuidance(status: status(
            sinkGroup: "100200300",
            groups: ["100200301", "100200302"]
        ))

        XCTAssertTrue(guidance.isComplete)
        XCTAssertTrue(guidance.missing.isEmpty)
        XCTAssertEqual(guidance.detail, "")
    }

    func testEmptyOrPartiallyFilledWhitelistIsIncomplete() {
        let empty = SetupGuidance(status: status(
            sinkGroup: "100200300",
            groups: []
        ))
        XCTAssertFalse(empty.isComplete)
        XCTAssertEqual(empty.missing, [.allowGroups])

        let mixed = SetupGuidance(status: status(
            sinkGroup: "100200300",
            groups: ["100200301", "REPLACE_WITH_GROUP_ID"]
        ))
        XCTAssertFalse(mixed.isComplete)
        XCTAssertEqual(mixed.missing, [.allowGroups])
    }

    func testSinkPlaceholderWithFilledWhitelistOnlyWarnsAboutSink() {
        let guidance = SetupGuidance(status: status(
            sinkGroup: "REPLACE_WITH_SINK_GROUP",
            groups: ["100200301"]
        ))

        XCTAssertFalse(guidance.isComplete)
        XCTAssertEqual(guidance.missing, [.sinkGroup])
        XCTAssertEqual(guidance.detail, "还缺：唯一目标群")
    }
}
