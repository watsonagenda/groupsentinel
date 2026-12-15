import XCTest
@testable import QunshaoEngine

/// 需求 §6 第 4 条：界面要能看到消息及其判定的
/// importance / category / reason。
/// 曾经 CardRow 只渲染 seq / 正文 / 来源，模型为什么这么判完全不显示——
/// 数据在 Card 里全都解析了，纯 UI 遗漏。这里把「呈现所需的字段必须可用」
/// 钉住，避免再退化。
final class CardJudgementTests: XCTestCase {

    /// 引擎真实响应里这三个字段必须存在且被 Card 接住。
    func testCardDecodesJudgementFields() throws {
        let json = """
        {"cards":[{"seq":1,"text":"今晚有维护通知，23:00 开始","group_id":"123456",
          "group_name":"测试群","sender_id":"1000001","sender_name":"群主","at_me":false,
          "ts":1797234819,"lane":"forward","state":"pending","importance":3,
          "suggested_lane":"forward","suggested_importance":3,
          "category":"维护通知","reason":"今晚 23:00 维护，时间明确需关注",
          "uncertain":false,"confidence":0.93,"verdict_by":"llm",
          "activity_kind":"other","effort":"low","fragment":false}],
         "lane_counts":{"forward":1}}
        """
        let resp = try JSONDecoder().decode(CardsResponse.self, from: Data(json.utf8))
        let card = try XCTUnwrap(resp.cards.first)

        XCTAssertEqual(card.importance, 3, "importance 必须解出来")
        XCTAssertEqual(card.category, "维护通知", "category 必须解出来")
        XCTAssertEqual(card.reason, "今晚 23:00 维护，时间明确需关注", "reason 必须解出来")
        XCTAssertEqual(card.verdictBy, "llm")
        XCTAssertEqual(card.lane, .forward)
    }

    /// 判定字段缺失时（老数据 / 模型未返回）必须安全降级，不能崩。
    func testJudgementFieldsTolerateMissing() throws {
        let json = """
        {"cards":[{"seq":2,"text":"普通闲聊","lane":"ignore","state":"pending","importance":1}],
         "lane_counts":{}}
        """
        let resp = try JSONDecoder().decode(CardsResponse.self, from: Data(json.utf8))
        let card = try XCTUnwrap(resp.cards.first)
        XCTAssertNil(card.category)
        XCTAssertNil(card.reason)
        XCTAssertEqual(card.importance, 1)
    }

    /// importance 语义：3 立即转发 / 2 进日报 / 1 忽略。
    /// UI 必须能据此映射成用户看得懂的文案。
    func testImportanceLaneTextCoversAllLevels() throws {
        // 文案取自 Domain.swift 的 LaneText（与 cards.js 的泳道名一致）
        XCTAssertEqual(LaneText.name(.forward), "立刻转发")
        XCTAssertEqual(LaneText.name(.digest), "进日报")
        XCTAssertEqual(LaneText.name(.deferred), "待定")
        XCTAssertEqual(LaneText.name(.ignore), "忽略")
        // 四种泳道都要有名字，缺一个界面就会出现空白标签
        XCTAssertEqual(Set(BoardModel.laneOrder), Set([Lane.forward, .digest, .deferred, .ignore]))
    }

    /// 「模型拿不准」必须能从前端数据看出来（红线第 5 条的界面体现）。
    func testUncertainIsVisibleInModel() throws {
        let json = """
        {"cards":[{"seq":3,"text":"边界消息","lane":"defer","state":"pending","importance":2,
          "category":"边界","reason":"信息不足","uncertain":true,"confidence":0.4}],
         "lane_counts":{}}
        """
        let resp = try JSONDecoder().decode(CardsResponse.self, from: Data(json.utf8))
        let card = try XCTUnwrap(resp.cards.first)
        XCTAssertTrue(card.uncertain, "uncertain 必须解出来，UI 才能提示「模型拿不准」")
        XCTAssertEqual(card.confidence, 0.4, accuracy: 0.001)
    }

    /// uncertain=true 但模型没给 category/reason 时，提示绝不能被整行吞掉。
    func testUncertainAloneStillHasVisibleJudgement() throws {
        let json = """
        {"cards":[{"seq":4,"text":"边界消息","lane":"defer","state":"suggested","importance":2,
          "uncertain":true,"confidence":0.4}],
         "lane_counts":{}}
        """
        let resp = try JSONDecoder().decode(CardsResponse.self, from: Data(json.utf8))
        let card = try XCTUnwrap(resp.cards.first)

        XCTAssertTrue(card.uncertain)
        XCTAssertNil(card.category)
        XCTAssertNil(card.reason)
        XCTAssertTrue(card.hasVisibleJudgement)
    }
}
