import XCTest
@testable import QunshaoEngine

final class SetupWizardTests: XCTestCase {
    private func status(
        sinkGroup: String = "100200301",
        groups: [String] = ["100200300"],
        dryRun: Bool = true,
        sourceHasAccessToken: Bool = true,
        llmProvider: String = "openai_compatible",
        llmBaseURL: String = "http://127.0.0.1:3425/v1",
        llmModel: String? = "magpie-local",
        llmHasKey: Bool = true
    ) -> StatusResponse {
        let escapedGroups = groups.map { value in
            "\"" + value
                .replacingOccurrences(of: "\\", with: "\\\\")
                .replacingOccurrences(of: "\"", with: "\\\"") + "\""
        }
        let model = llmModel.map { "\"\($0)\"" } ?? "null"
        let body = """
        {"version":"0.7.0","uptime_seconds":1,"source_connected":false,
         "source_has_access_token":\(sourceHasAccessToken),"dropped":0,
         "dry_run":\(dryRun),"sink_group":"\(sinkGroup)","groups":[\(escapedGroups.joined(separator: ","))],
         "counts":{"total":0,"immediate":0,"digest":0,"ignored":0},"pending":0,
         "llm_provider":"\(llmProvider)","llm_base_url":"\(llmBaseURL)",
         "llm_model":\(model),"llm_has_key":\(llmHasKey),"webui_host":"127.0.0.1",
         "webui_port":8092,"train":{"collected":0},"profile":""}
        """
        return try! JSONDecoder().decode(StatusResponse.self, from: Data(body.utf8))
    }

    func testGroupInputSplitsTrimsDeduplicatesAndRejectsInvalidIDs() {
        var draft = SetupWizardDraft()
        draft.allowGroupsText = "100200300, 100200301\n100200300"
        XCTAssertEqual(draft.allowGroups, ["100200300", "100200301"])

        draft.allowGroupsText = "100200300, not-a-group"
        XCTAssertFalse(draft.canAdvance(from: .allowGroups))
        XCTAssertEqual(draft.validationMessage(for: .allowGroups), "群号必须是 4–12 位数字")
    }

    func testStepsRequireTheirOwnFieldsBeforeAdvancing() {
        var draft = SetupWizardDraft()
        XCTAssertEqual(draft.step, .allowGroups)
        draft.allowGroupsText = "bad"
        XCTAssertFalse(draft.advance())

        draft.allowGroupsText = "100200300"
        XCTAssertTrue(draft.advance())
        XCTAssertEqual(draft.step, .sinkAndDryRun)

        XCTAssertFalse(draft.advance())
        draft.sinkGroup = "100200301"
        XCTAssertTrue(draft.advance())
        XCTAssertEqual(draft.step, .llm)
    }

    func testDraftBuildsOneCompleteConfigRequest() {
        var draft = SetupWizardDraft()
        draft.allowGroupsText = "100200300,100200301"
        draft.sinkGroup = "100200301"
        draft.dryRun = true
        draft.llmBaseURL = "http://127.0.0.1:3425/v1"
        draft.llmAPIKey = "{{SECRET_j8eoxhzi}}"
        draft.llmModel = "magpie-local"
        draft.sourceAccessToken = "{{SECRET_lvc00jxd}}"

        let request = draft.buildRequest()
        XCTAssertEqual(request.allowGroups, ["100200300", "100200301"])
        XCTAssertEqual(request.sinkGroup, "100200301")
        XCTAssertEqual(request.dryRun, true)
        XCTAssertEqual(request.sourceAccessToken, "{{SECRET_lvc00jxd}}")
        XCTAssertEqual(request.llmProvider, "openai_compatible")
        XCTAssertEqual(request.llmBaseURL, "http://127.0.0.1:3425/v1")
        XCTAssertEqual(request.llmAPIKey, "{{SECRET_j8eoxhzi}}")
        XCTAssertEqual(request.llmModel, "magpie-local")
    }

    func testModelURLAndTokenValidationMatchesServerBoundary() {
        var draft = SetupWizardDraft()
        draft.allowGroupsText = "100200300"
        draft.sinkGroup = "100200301"
        draft.llmBaseURL = "https://user:demo-user@example.com/v1?key=`+secret+`"
        draft.llmAPIKey = "{{SECRET_j8eoxhzi}}"
        draft.llmModel = "magpie-local"
        draft.sourceAccessToken = "short"

        XCTAssertFalse(draft.canAdvance(from: .llm))
        XCTAssertEqual(draft.validationMessage(for: .llm), "Base URL 必须是 HTTP(S) 地址，且不能带账号、查询或片段")
        XCTAssertFalse(draft.canAdvance(from: .sourceAccessToken))
        XCTAssertEqual(draft.validationMessage(for: .sourceAccessToken), "协议端令牌需为 8–256 个非空白字符")

        draft.sourceAccessToken = "REPLACE_WITH_ACCESS_TOKEN"
        XCTAssertFalse(draft.canAdvance(from: .sourceAccessToken))
        XCTAssertEqual(draft.validationMessage(for: .sourceAccessToken), "请替换模板里的协议端访问令牌")

        draft.sourceAccessToken = "Replace_With_Access_Token"
        XCTAssertFalse(draft.canAdvance(from: .sourceAccessToken))
        XCTAssertEqual(draft.validationMessage(for: .sourceAccessToken), "请替换模板里的协议端访问令牌")

        draft.sourceAccessToken = "Replace_With_Access_Token"
        XCTAssertFalse(draft.canAdvance(from: .sourceAccessToken))
        XCTAssertEqual(draft.validationMessage(for: .sourceAccessToken), "请替换模板里的协议端访问令牌")
    }

    func testModelRequiresKeyAndModelName() {
        var draft = SetupWizardDraft()
        draft.llmBaseURL = "http://127.0.0.1:3425/v1"
        XCTAssertEqual(draft.validationMessage(for: .llm), "API Key 不能为空")

        draft.llmAPIKey = "{{SECRET_j8eoxhzi}}"
        XCTAssertEqual(draft.validationMessage(for: .llm), "模型名称不能为空")

        draft.llmModel = "magpie-local"
        XCTAssertNil(draft.validationMessage(for: .llm))
    }

    func testModelURLRejectsEmptyQueryMarkerLikeServerValidation() {
        var draft = SetupWizardDraft()
        draft.llmBaseURL = "http://127.0.0.1:3425/v1?"
        draft.llmAPIKey = "{{SECRET_j8eoxhzi}}"
        draft.llmModel = "magpie-local"

        XCTAssertFalse(draft.canAdvance(from: .llm))
        XCTAssertEqual(
            draft.validationMessage(for: .llm),
            "Base URL 必须是 HTTP(S) 地址，且不能带账号、查询或片段"
        )
    }

    func testDeferringKeepsDraftWithoutPretendingSetupIsComplete() {
        var draft = SetupWizardDraft()
        draft.allowGroupsText = "100200300"
        draft.deferUntilLater()

        XCTAssertTrue(draft.isDeferred)
        XCTAssertEqual(draft.allowGroupsText, "100200300")
        XCTAssertFalse(draft.isReadyToSave)

        draft.resume()
        XCTAssertFalse(draft.isDeferred)
    }

    func testSuccessfulSaveCanClearOnlySecrets() {
        var draft = SetupWizardDraft()
        draft.allowGroupsText = "100200300"
        draft.sinkGroup = "100200301"
        draft.llmBaseURL = "http://127.0.0.1:3425/v1"
        draft.llmAPIKey = "{{SECRET_j8eoxhzi}}"
        draft.llmModel = "magpie-local"
        draft.sourceAccessToken = "{{SECRET_lvc00jxd}}"

        draft.clearSecrets()

        XCTAssertEqual(draft.allowGroupsText, "100200300")
        XCTAssertEqual(draft.llmAPIKey, "")
        XCTAssertEqual(draft.sourceAccessToken, "")
    }

    func testExistingConfigIsPrefilledAndUnchangedFieldsAreNotResubmitted() {
        let draft = SetupWizardDraft(status: status(dryRun: false))

        XCTAssertEqual(draft.allowGroups, ["100200300"])
        XCTAssertEqual(draft.sinkGroup, "100200301")
        XCTAssertFalse(draft.dryRun)
        XCTAssertEqual(draft.llmBaseURL, "http://127.0.0.1:3425/v1")
        XCTAssertEqual(draft.llmModel, "magpie-local")
        XCTAssertTrue(draft.canAdvance(from: .llm))
        XCTAssertTrue(draft.canAdvance(from: .sourceAccessToken))

        let request = draft.buildRequest()
        XCTAssertNil(request.allowGroups)
        XCTAssertNil(request.sinkGroup)
        XCTAssertNil(request.dryRun)
        XCTAssertNil(request.llmProvider)
        XCTAssertNil(request.llmBaseURL)
        XCTAssertNil(request.llmAPIKey)
        XCTAssertNil(request.llmModel)
        XCTAssertNil(request.sourceAccessToken)
    }

    func testExistingConfigOnlySubmitsEditedFieldsAndNewSecret() {
        var draft = SetupWizardDraft(status: status())
        draft.allowGroupsText = "100200300\n100200302"
        draft.sourceAccessToken = "{{SECRET_jvomhqxa}}"
        draft.llmAPIKey = "{{SECRET_vr3p2y9n}}"

        let request = draft.buildRequest()
        XCTAssertEqual(request.allowGroups, ["100200300", "100200302"])
        XCTAssertNil(request.sinkGroup)
        XCTAssertNil(request.dryRun)
        XCTAssertNil(request.llmProvider)
        XCTAssertNil(request.llmBaseURL)
        XCTAssertEqual(request.llmAPIKey, "{{SECRET_vr3p2y9n}}")
        XCTAssertNil(request.llmModel)
        XCTAssertEqual(request.sourceAccessToken, "{{SECRET_jvomhqxa}}")
    }

    func testExistingMixedGroupListRewritesTemplateEntriesOnSave() {
        let draft = SetupWizardDraft(status: status(groups: ["100200300", "REPLACE_WITH_GROUP_ID"]))

        XCTAssertEqual(draft.allowGroups, ["100200300"])
        XCTAssertNil(draft.validationMessage(for: .allowGroups))

        let request = draft.buildRequest()
        XCTAssertEqual(request.allowGroups, ["100200300"])
        XCTAssertNil(request.sinkGroup)
    }

    func testTemplateStatusStillProducesCompleteFirstRunDraft() {
        var draft = SetupWizardDraft(status: status(
            sinkGroup: "REPLACE_WITH_SINK_GROUP",
            groups: ["REPLACE_WITH_GROUP_ID"],
            sourceHasAccessToken: false,
            llmProvider: "off",
            llmBaseURL: "",
            llmModel: nil,
            llmHasKey: false
        ))
        XCTAssertTrue(draft.allowGroups.isEmpty)
        XCTAssertTrue(draft.sinkGroup.isEmpty)
        XCTAssertEqual(draft.llmBaseURL, "http://127.0.0.1:3425/v1")

        draft.allowGroupsText = "100200300"
        draft.sinkGroup = "100200301"
        draft.llmAPIKey = "{{SECRET_j8eoxhzi}}"
        draft.llmModel = "magpie-local"
        draft.sourceAccessToken = "{{SECRET_lvc00jxd}}"

        XCTAssertTrue(draft.isReadyToSave)
        let request = draft.buildRequest()
        XCTAssertEqual(request.allowGroups, ["100200300"])
        XCTAssertEqual(request.sinkGroup, "100200301")
        XCTAssertEqual(request.dryRun, true)
        XCTAssertEqual(request.llmProvider, "openai_compatible")
        XCTAssertEqual(request.llmBaseURL, "http://127.0.0.1:3425/v1")
        XCTAssertEqual(request.llmAPIKey, "{{SECRET_j8eoxhzi}}")
        XCTAssertEqual(request.llmModel, "magpie-local")
        XCTAssertEqual(request.sourceAccessToken, "{{SECRET_lvc00jxd}}")
    }
}
