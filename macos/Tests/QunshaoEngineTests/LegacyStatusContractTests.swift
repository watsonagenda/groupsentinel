import XCTest
@testable import QunshaoEngine

final class LegacyStatusContractTests: XCTestCase {
    // 旧引擎没有 llm_* 和 source_has_access_token；新壳必须按安全默认值继续解码。
    func testLegacyStatusWithoutNewFieldsDecodes() throws {
        let json = """
        {"version":"0.6.0","uptime_seconds":1,"source_connected":false,"dropped":0,
         "dry_run":true,"sink_group":"target-group","groups":["group-1"],
         "counts":{"total":0,"immediate":0,"digest":0,"ignored":0},"pending":0,
         "webui_host":"127.0.0.1","webui_port":8092,"train":{"collected":0},"profile":""}
        """
        let status = try JSONDecoder().decode(StatusResponse.self, from: Data(json.utf8))

        XCTAssertFalse(status.sourceHasAccessToken)
        XCTAssertEqual(status.llmProvider, "off")
        XCTAssertEqual(status.llmBaseURL, "")
        XCTAssertNil(status.llmModel)
        XCTAssertFalse(status.llmHasKey)
    }
}
