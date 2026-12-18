import XCTest
@testable import QunshaoEngine

/// 第 4 步：训练 / 分析 / 规则 / 助理的契约解码与请求形状。
/// 这些测试不碰网络；网络路径和超时由 CI 的 `swift test` 门覆盖。
final class Step4Tests: XCTestCase {
    private func decode<T: Decodable>(_ type: T.Type, _ json: String) throws -> T {
        try JSONDecoder().decode(T.self, from: Data(json.utf8))
    }

    // MARK: - 训练

    func testTrainStatusDecodesFullSession() throws {
        let json = """
        {"session":{"id":"t1","status":"reviewing","start_seq":10,
                    "target_count":400,"target_hours":168,"started_at":1700000000},
         "collected":37}
        """
        let s = try decode(TrainStatus.self, json)
        XCTAssertEqual(s.session?.id, "t1")
        XCTAssertEqual(s.session?.status, "reviewing")
        XCTAssertEqual(s.session?.startSeq, 10)
        XCTAssertEqual(s.session?.targetCount, 400)
        XCTAssertEqual(s.session?.targetHours, 168)
        XCTAssertEqual(s.collected, 37)
    }

    func testEmptyTrainResponseDefaultsToNoSession() throws {
        let s = try decode(TrainStatus.self, #"{"collected":0}"#)
        XCTAssertNil(s.session)
        XCTAssertEqual(s.collected, 0)
        XCTAssertTrue(TrainStatus.empty.session == nil)
    }

    func testTrainStartRequestUsesServerFieldNames() throws {
        let data = try JSONEncoder().encode(TrainStartRequest(targetCount: 400, targetHours: 168))
        let obj = try JSONSerialization.jsonObject(with: data) as! [String: Any]
        XCTAssertEqual(obj["target_count"] as? Int, 400)
        XCTAssertEqual(obj["target_hours"] as? Int, 168)
    }

    func testTrainStatusReportsWhetherSamplingNeedsPolling() throws {
        let collecting = try decode(TrainStatus.self,
        #"{"session":{"id":"t1","status":"collecting"}}"#)
        let analyzing = try decode(TrainStatus.self,
        #"{"session":{"id":"t2","status":"analyzing"}}"#)
        let reviewing = try decode(TrainStatus.self,
        #"{"session":{"id":"t3","status":"reviewing"}}"#)

        XCTAssertTrue(collecting.isActive)
        XCTAssertTrue(analyzing.isActive)
        XCTAssertFalse(reviewing.isActive)
        XCTAssertFalse(TrainStatus.empty.isActive)
    }

    func testTrainingPollingSurvivesFirstRefreshFailureAfterStart() throws {
        let collecting = try decode(TrainStatus.self,
        #"{"session":{"id":"t1","status":"collecting"},"collected":3}"#)
        let done = try decode(TrainStatus.self,
        #"{"session":{"id":"t1","status":"done"},"collected":10}"#)
        var polling = TrainingPollingState()

        polling.startAccepted(collecting)
        polling.refreshFailed()
        XCTAssertTrue(polling.needsPolling)
        XCTAssertEqual(polling.status.collected, 3)

        polling.refreshSucceeded(done)
        XCTAssertFalse(polling.needsPolling)
        XCTAssertEqual(polling.status.collected, 10)
    }

    // MARK: - 分析

    func testAnalysisStatusDecodesJobAndLatest() throws {
        let json = """
        {"job":{"id":"an_1","status":"running","started_at":10},
         "latest":{"id":"a1","created_at":9,"accepted":false,
                   "input_count":42,"rule_count":3,"has_profile":true,
                   "session_id":"t1"}}
        """
        let s = try decode(AnalysisStatus.self, json)
        XCTAssertEqual(s.job?.id, "an_1")
        XCTAssertEqual(s.job?.status, "running")
        XCTAssertEqual(s.latest?.id, "a1")
        XCTAssertEqual(s.latest?.inputCount, 42)
        XCTAssertEqual(s.latest?.ruleCount, 3)
        XCTAssertTrue(s.latest?.hasProfile ?? false)
    }

    func testAnalysisRecordToleratesMissingOptionalFields() throws {
        let json = """
        {"id":"a2","rules":[{"id":"r1","kind":"drop","pattern":"秒杀|限量"},
                            {"id":"r2","kind":"hint","title":"提醒"}],
         "examples":[{"seq":8,"text":"x"}],
         "unknown_future":{"ok":true}}
        """
        let a = try decode(AnalysisRecord.self, json)
        XCTAssertEqual(a.id, "a2")
        XCTAssertEqual(a.inputCount, 0)
        XCTAssertFalse(a.accepted)
        XCTAssertEqual(a.rules.count, 2)
        XCTAssertEqual(a.rules.first?.pattern, "秒杀|限量")
        XCTAssertEqual(a.examples.first?.text, "x")
    }

    func testAnalysisAcceptRequestAndAckUseServerShape() throws {
        let req = AnalysisAcceptRequest(applyProfile: true, ruleIdxs: [0, 2], enable: false, sessionID: "t1")
        let reqObj = try JSONSerialization.jsonObject(with: JSONEncoder().encode(req)) as! [String: Any]
        XCTAssertEqual(reqObj["apply_profile"] as? Bool, true)
        XCTAssertEqual(reqObj["rule_idxs"] as? [Int], [0, 2])
        XCTAssertEqual(reqObj["enable"] as? Bool, false)
        XCTAssertEqual(reqObj["session_id"] as? String, "t1")

        let ack = try decode(AnalysisAcceptAck.self,
        #"{"profile_saved":true,"rules_created":[{"id":"r9","kind":"hint"}],"train":{"collected":1}}"#)
        XCTAssertTrue(ack.profileSaved)
        XCTAssertEqual(ack.rulesCreated.first?.id, "r9")
        XCTAssertEqual(ack.train?.collected, 1)
    }

    func testAnalysisStartAckReportsRunningJob() throws {
        let running = try decode(AnalysisStartAck.self,
        #"{"job":{"id":"an_1","status":"running"}}"#)
        let finished = try decode(AnalysisStartAck.self,
        #"{"job":{"id":"an_2","status":"done"}}"#)
        let empty = try decode(AnalysisStartAck.self, #"{}"#)

        XCTAssertTrue(running.started)
        XCTAssertFalse(finished.started)
        XCTAssertFalse(empty.started)
    }

    func testAnalysisPollingSurvivesFirstRefreshFailureAfterStart() throws {
        let ack = try decode(AnalysisStartAck.self,
        #"{"job":{"id":"an_1","status":"running"}}"#)
        var polling = AnalysisPollingState()

        polling.startAccepted(ack)
        polling.refreshFailed()
        XCTAssertTrue(polling.needsPolling(for: .empty))

        polling.refreshSucceeded(.empty)
        XCTAssertFalse(polling.needsPolling(for: .empty))
    }

    func testAnalysisPollingStopsWhenRefreshReportsCompletedJob() throws {
        let running = try decode(AnalysisStatus.self,
        #"{"job":{"id":"an_1","status":"running"}}"#)
        let done = try decode(AnalysisStatus.self,
        #"{"job":{"id":"an_1","status":"done"}}"#)
        var polling = AnalysisPollingState()

        polling.refreshSucceeded(running)
        XCTAssertTrue(polling.needsPolling(for: running))

        polling.refreshSucceeded(done)
        XCTAssertFalse(polling.needsPolling(for: done))
    }

    func testDigestPreviewScopesStayWithinServerRange() {
        XCTAssertEqual(DigestPreviewScope.allCases.map(\.rawValue), [24, 168])
        XCTAssertEqual(DigestPreviewScope.allCases.map(\.title), ["24 小时", "7 天"])
        XCTAssertTrue(DigestPreviewScope.allCases.allSatisfy { (1...168).contains($0.rawValue) })
    }

    // MARK: - 规则

    func testRuleRecordDecodesAllCurrentFieldsAndInvalidFlag() throws {
        let json = """
        {"id":"r3","kind":"keep","pattern":"截止|限量","title":"关注限量",
         "description":"活动相关","condition":"出现截止时间","exception":"纯广告",
         "scope":"*","source":"assistant","examples":["x"],
         "disabled":true,"deleted":false,"ts":9,"invalid":true}
        """
        let r = try decode(RuleRecord.self, json)
        XCTAssertEqual(r.kind, "keep")
        XCTAssertEqual(r.source, "assistant")
        XCTAssertTrue(r.disabled)
        XCTAssertTrue(r.invalid)
        XCTAssertEqual(r.examples, ["x"])
    }

    func testRuleCreateRequestOmitsNilExamplesAndDisabled() throws {
        let req = RuleCreateRequest(kind: "hint", title: "提醒", description: "说明",
                                    condition: "限时", exception: "广告", pattern: "")
        let obj = try JSONSerialization.jsonObject(with: JSONEncoder().encode(req)) as! [String: Any]
        XCTAssertEqual(obj["kind"] as? String, "hint")
        XCTAssertEqual(obj["scope"] as? String, "*")
        XCTAssertNil(obj["examples"])
        XCTAssertNil(obj["disabled"])
    }

    func testRuleUpdateRequestOmitsUnchangedFields() throws {
        var req = RuleUpdateRequest()
        req.disabled = false
        let obj = try JSONSerialization.jsonObject(with: JSONEncoder().encode(req)) as! [String: Any]
        XCTAssertEqual(obj["disabled"] as? Bool, false)
        XCTAssertNil(obj["title"])
        XCTAssertNil(obj["pattern"])
    }

    func testRuleReplayResultDecodesMetricsAndSamples() throws {
        let json = """
        {"results":[{"source":"rule:r1","kind":"drop","title":"广告",
                     "replayable":true,"hits":4,"hit_positive":1,"hit_negative":3,
                     "precision":0.75,"coverage":0.5,
                     "hit_samples":[{"seq":1,"text":"a","label_importance":1}],
                     "false_positive_samples":[{"seq":2,"text":"b","label_importance":3}],
                     "warnings":["会误伤 1 条用户标为重要/日报的消息"]}]}
        """
        let r = try decode(RuleReplayResponse.self, json)
        XCTAssertEqual(r.results.first?.hits, 4)
        XCTAssertEqual(r.results.first?.hitPositive, 1)
        XCTAssertEqual(r.results.first?.hitNegative, 3)
        XCTAssertEqual(r.results.first?.hitSamples.first?.seq, 1)
        XCTAssertEqual(r.results.first?.falsePositiveSamples.first?.labelImportance, 3)
    }

    // MARK: - 助理

    func testAssistantDraftResponseDecodesProposalsAndDisclaimer() throws {
        let json = """
        {"reply":"我整理成 1 条","proposals":[{"id":"r_as_1","kind":"hint",
          "title":"内部价","description":"淘宝客例外","disabled":true}],
         "disclaimer":"助理只帮你整理筛选规则，不会发送任何消息。"}
        """
        let a = try decode(AssistantDraftResponse.self, json)
        XCTAssertTrue(a.reply.contains("整理"))
        XCTAssertEqual(a.proposals.first?.kind, "hint")
        XCTAssertTrue(a.proposals.first?.disabled ?? false)
        XCTAssertTrue(a.disclaimer.contains("不会发送任何消息"))
    }

    func testAssistantDraftRequestUsesCardSeqsField() throws {
        let data = try JSONEncoder().encode(AssistantDraftRequest(explanation: "说明", cardSeqs: [1, 2]))
        let obj = try JSONSerialization.jsonObject(with: data) as! [String: Any]
        XCTAssertEqual(obj["explanation"] as? String, "说明")
        XCTAssertEqual(obj["card_seqs"] as? [Int64], [1, 2])
    }
}
