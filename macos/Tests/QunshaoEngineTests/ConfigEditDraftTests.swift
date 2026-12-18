import XCTest
@testable import QunshaoEngine

final class ConfigEditDraftTests: XCTestCase {
    func testUnchangedDraftProducesEmptyRequest() throws {
        let config = try Self.config()
        let draft = ConfigEditDraft(config: config)
        let request = draft.buildRequest(against: config)

        XCTAssertNil(request.allowGroups)
        XCTAssertNil(request.sinkGroup)
        XCTAssertNil(request.dryRun)
        XCTAssertNil(request.trainMinConfirmed)
        XCTAssertNil(request.llmProvider)
        XCTAssertNil(request.llmBaseURL)
        XCTAssertNil(request.llmAPIKey)
        XCTAssertNil(request.llmModel)
        XCTAssertNil(request.confirmSinkChange)
        XCTAssertNil(request.confirmDisableDryRun)
    }

    func testBlankAPIKeyIsNeverSent() throws {
        let config = try Self.config()
        var draft = ConfigEditDraft(config: config)
        draft.llmAPIKey = " \n\t "

        XCTAssertNil(draft.buildRequest(against: config).llmAPIKey)
    }

    func testChangedModelFieldsAndNewKeyAreSent() throws {
        let config = try Self.config(llmProvider: "off")
        var draft = ConfigEditDraft(config: config)
        draft.llmProvider = "openai_compatible"
        draft.llmBaseURL = "  http://127.0.0.1:3425/v1  "
        draft.llmModel = "group/qunshao-judge"
        draft.llmAPIKey = "new-secret"

        let request = draft.buildRequest(against: config)

        XCTAssertEqual(request.llmProvider, "openai_compatible")
        XCTAssertEqual(request.llmBaseURL, "http://127.0.0.1:3425/v1")
        XCTAssertEqual(request.llmModel, "group/qunshao-judge")
        XCTAssertEqual(request.llmAPIKey, "new-secret")
    }

    func testConfirmationsAndGroupParsingAreCarriedIntoRequest() throws {
        let config = try Self.config()
        var draft = ConfigEditDraft(config: config)
        draft.allowGroupsText = "123456， 234567\n345678"
        draft.sinkGroup = "876543"
        draft.dryRun = false

        let request = draft.buildRequest(
            against: config,
            confirmSink: true,
            confirmDryRun: true
        )

        XCTAssertEqual(request.allowGroups, ["123456", "234567", "345678"])
        XCTAssertEqual(request.sinkGroup, "876543")
        XCTAssertEqual(request.dryRun, false)
        XCTAssertEqual(request.confirmSinkChange, true)
        XCTAssertEqual(request.confirmDisableDryRun, true)
    }

    func testRequestDoesNotRewriteUnchangedFields() throws {
        let config = try Self.config()
        var draft = ConfigEditDraft(config: config)
        draft.trainTargetCount = 250

        let request = draft.buildRequest(against: config)

        XCTAssertEqual(request.trainTargetCount, 250)
        XCTAssertNil(request.trainTargetHours)
        XCTAssertNil(request.trainMinConfirmed)
        XCTAssertNil(request.allowGroups)
    }

    func testConfirmationAccumulatesOnRequestSnapshotOnly() throws {
        let config = try Self.config()
        var draft = ConfigEditDraft(config: config)
        draft.sinkGroup = "876543"
        draft.dryRun = false

        let original = draft.buildRequest(against: config)
        let sinkConfirmed = ConfigEditDraft.addingConfirmation(
            to: original,
            for: .confirmSinkChange
        )
        let bothConfirmed = ConfigEditDraft.addingConfirmation(
            to: sinkConfirmed,
            for: .confirmDisableDryRun
        )

        XCTAssertNil(original.confirmSinkChange)
        XCTAssertNil(original.confirmDisableDryRun)
        XCTAssertEqual(sinkConfirmed.confirmSinkChange, true)
        XCTAssertNil(sinkConfirmed.confirmDisableDryRun)
        XCTAssertEqual(bothConfirmed.confirmSinkChange, true)
        XCTAssertEqual(bothConfirmed.confirmDisableDryRun, true)
    }

    func testDraftEqualityTracksTypedKeyWithoutTreatingWhitespaceAsSavedKey() throws {
        let config = try Self.config()
        var draft = ConfigEditDraft(config: config)

        XCTAssertEqual(draft, ConfigEditDraft(config: config))
        draft.llmAPIKey = " "
        XCTAssertNotEqual(draft, ConfigEditDraft(config: config))
        XCTAssertNil(draft.buildRequest(against: config).llmAPIKey)
    }

    private static func config(llmProvider: String = "openai_compatible") throws -> ConfigSnapshot {
        let json = """
        {
          "allow_groups": ["123456"],
          "sink_group": "654321",
          "dry_run": true,
          "source_has_access_token": true,
          "llm": {
            "provider": "\(llmProvider)",
            "base_url": "http://127.0.0.1:3425/v1",
            "model": "old-model",
            "has_key": true
          },
          "train": {
            "target_count": 400,
            "target_hours": 168,
            "max_count": 5000,
            "min_confirmed": 30
          },
          "webui_host": "127.0.0.1",
          "webui_port": 8092,
          "overrides_path": "/tmp/config.overrides.yaml"
        }
        """
        return try JSONDecoder().decode(ConfigSnapshot.self, from: Data(json.utf8))
    }
}
