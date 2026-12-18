import XCTest
@testable import QunshaoEngine

final class SetupGuidanceTests: XCTestCase {
    private func status(
        sinkGroup: String,
        groups: [String],
        sourceHasAccessToken: Bool = false,
        llmProvider: String = "off",
        llmBaseURL: String = "",
        llmModel: String? = nil,
        llmHasKey: Bool = false
    ) -> StatusResponse {
        let escaped = groups.map { value in
            "\"" + value
                .replacingOccurrences(of: "\\", with: "\\\\")
                .replacingOccurrences(of: "\"", with: "\\\"") + "\""
        }
        let model = llmModel.map { "\"\($0)\"" } ?? "null"
        let body = """
        {"version":"0.6.0","uptime_seconds":1,"source_connected":false,
         "source_has_access_token":\(sourceHasAccessToken),"dropped":0,
         "dry_run":true,"sink_group":"\(sinkGroup)","groups":[\(escaped.joined(separator: ","))],
         "counts":{"total":0,"immediate":0,"digest":0,"ignored":0},"pending":0,
         "llm_provider":"\(llmProvider)","llm_base_url":"\(llmBaseURL)",
         "llm_model":\(model),"llm_has_key":\(llmHasKey),"webui_host":"127.0.0.1",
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
        XCTAssertEqual(guidance.missing, [.accessToken, .allowGroups, .sinkGroup, .llm])
        XCTAssertEqual(guidance.detail, "还缺：消息引擎访问令牌、监控群白名单、模型服务、唯一目标群")
    }

    func testFilledStatusHasNoBanner() {
        let guidance = SetupGuidance(status: status(
            sinkGroup: "100200300",
            groups: ["100200301", "100200302"],
            sourceHasAccessToken: true,
            llmProvider: "openai_compatible",
            llmBaseURL: "http://127.0.0.1:3425/v1",
            llmModel: "magpie-local",
            llmHasKey: true
        ))

        XCTAssertTrue(guidance.isComplete)
        XCTAssertTrue(guidance.missing.isEmpty)
        XCTAssertEqual(guidance.detail, "")
    }

    func testEmptyOrPartiallyFilledWhitelistIsIncomplete() {
        let empty = SetupGuidance(status: status(
            sinkGroup: "100200300",
            groups: [],
            sourceHasAccessToken: true,
            llmProvider: "openai_compatible",
            llmBaseURL: "http://127.0.0.1:3425/v1",
            llmModel: "magpie-local",
            llmHasKey: true
        ))
        XCTAssertFalse(empty.isComplete)
        XCTAssertEqual(empty.missing, [.allowGroups])

        let mixed = SetupGuidance(status: status(
            sinkGroup: "100200300",
            groups: ["100200301", "REPLACE_WITH_GROUP_ID"],
            sourceHasAccessToken: true,
            llmProvider: "openai_compatible",
            llmBaseURL: "http://127.0.0.1:3425/v1",
            llmModel: "magpie-local",
            llmHasKey: true
        ))
        XCTAssertFalse(mixed.isComplete)
        XCTAssertEqual(mixed.missing, [.allowGroups])
    }

    func testSinkPlaceholderWithFilledWhitelistOnlyWarnsAboutSink() {
        let guidance = SetupGuidance(status: status(
            sinkGroup: "REPLACE_WITH_SINK_GROUP",
            groups: ["100200301"],
            sourceHasAccessToken: true,
            llmProvider: "openai_compatible",
            llmBaseURL: "http://127.0.0.1:3425/v1",
            llmModel: "magpie-local",
            llmHasKey: true
        ))

        XCTAssertFalse(guidance.isComplete)
        XCTAssertEqual(guidance.missing, [.sinkGroup])
        XCTAssertEqual(guidance.detail, "还缺：唯一目标群")
    }

    func testEmptyOrTemplateSinkIsIncomplete() {
        for sink in ["", "REPLACE_WITH_SINK_GROUP"] {
            let guidance = SetupGuidance(status: status(
                sinkGroup: sink,
                groups: ["100200301"],
                sourceHasAccessToken: true,
                llmProvider: "openai_compatible",
                llmBaseURL: "http://127.0.0.1:3425/v1",
                llmModel: "magpie-local",
                llmHasKey: true
            ))

            XCTAssertFalse(guidance.isComplete, "目标群不应接受空值或模板前缀：\(sink)")
            XCTAssertEqual(guidance.missing, [.sinkGroup])
        }
    }

    func testSinkPlaceholderCaseVariantsAreIncomplete() {
        for sink in ["replace_with_sink_group", "Replace_With_Sink_Group"] {
            let guidance = SetupGuidance(status: status(
                sinkGroup: sink,
                groups: ["100200301"],
                sourceHasAccessToken: true,
                llmProvider: "openai_compatible",
                llmBaseURL: "http://127.0.0.1:3425/v1",
                llmModel: "magpie-local",
                llmHasKey: true
            ))

            XCTAssertFalse(guidance.isComplete, "目标群不应接受占位符大小写变体：\(sink)")
            XCTAssertEqual(guidance.missing, [.sinkGroup])
        }
    }

    func testPlaceholderAccessTokenIsStillIncomplete() {
        let guidance = SetupGuidance(status: status(
            sinkGroup: "100200300",
            groups: ["100200301"],
            sourceHasAccessToken: false,
            llmProvider: "openai_compatible",
            llmBaseURL: "http://127.0.0.1:3425/v1",
            llmModel: "magpie-local",
            llmHasKey: true
        ))

        XCTAssertEqual(guidance.missing, [.accessToken])
    }

    func testDisabledOrIncompleteModelIsStillIncomplete() {
        let disabled = SetupGuidance(status: status(
            sinkGroup: "100200300",
            groups: ["100200301"],
            sourceHasAccessToken: true,
            llmProvider: "off",
            llmBaseURL: "http://127.0.0.1:3425/v1",
            llmModel: "magpie-local",
            llmHasKey: true
        ))
        XCTAssertEqual(disabled.missing, [.llm])

        let missingModel = SetupGuidance(status: status(
            sinkGroup: "100200300",
            groups: ["100200301"],
            sourceHasAccessToken: true,
            llmProvider: "openai_compatible",
            llmBaseURL: "http://127.0.0.1:3425/v1",
            llmModel: "",
            llmHasKey: true
        ))
        XCTAssertEqual(missingModel.missing, [.llm])

        let missingKey = SetupGuidance(status: status(
            sinkGroup: "100200300",
            groups: ["100200301"],
            sourceHasAccessToken: true,
            llmProvider: "openai_compatible",
            llmBaseURL: "http://127.0.0.1:3425/v1",
            llmModel: "magpie-local",
            llmHasKey: false
        ))
        XCTAssertEqual(missingKey.missing, [.llm])

        let invalidURL = SetupGuidance(status: status(
            sinkGroup: "100200300",
            groups: ["100200301"],
            sourceHasAccessToken: true,
            llmProvider: "openai_compatible",
            llmBaseURL: "not-a-url",
            llmModel: "magpie-local",
            llmHasKey: true
        ))
        XCTAssertEqual(invalidURL.missing, [.llm])
    }

    // 请求失败不是配置检查结果：没有真实 status 时不能编造一份「未完成」，
    // 否则壳会把已有配置当成首次启动，并打开可整体覆盖配置的向导。
    func testUnknownStatusDoesNotInventIncompleteGuidance() {
        XCTAssertNil(SetupGuidance.recovering(from: nil))
    }

    // 轮询是每 15 秒一次的：已经拿到过真实 status 就不能被兜底打回占位态，
    // 否则用户已经填好的项会被误报成缺失。
    func testRecoveringKeepsPreviouslyKnownGuidance() {
        let complete = SetupGuidance(status: status(
            sinkGroup: "100200300",
            groups: ["100200301"],
            sourceHasAccessToken: true,
            llmProvider: "openai_compatible",
            llmBaseURL: "http://127.0.0.1:3425/v1",
            llmModel: "magpie-local",
            llmHasKey: true
        ))

        XCTAssertEqual(SetupGuidance.recovering(from: complete), complete)
    }
}
