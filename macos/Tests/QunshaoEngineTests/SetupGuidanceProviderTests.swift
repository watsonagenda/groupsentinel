import XCTest
@testable import QunshaoEngine

final class SetupGuidanceProviderTests: XCTestCase {
    // 与服务端同构：provider 不是 off 就视为启用模型，由服务端拒绝不认识的值。
    func testUnknownEnabledProviderMatchesServerSemantics() {
        let status = try! JSONDecoder().decode(StatusResponse.self, from: Data("""
        {"version":"0.6.0","source_connected":true,
         "source_has_access_token":true,"dry_run":true,
         "sink_group":"100200300","groups":["100200301"],
         "llm_provider":"custom_openai","llm_base_url":"http://127.0.0.1:3425/v1",
         "llm_model":"magpie-local","llm_has_key":true}
        """.utf8))

        let guidance = SetupGuidance(status: status)
        XCTAssertTrue(guidance.isComplete)
    }
}
