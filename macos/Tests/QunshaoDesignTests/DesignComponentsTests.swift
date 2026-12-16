import SwiftUI
import XCTest
@testable import QunshaoDesign

final class DesignComponentsTests: XCTestCase {
    func testCardBuildsWithStates() {
        let idle = DesignCard { Text("普通卡片") }
        let hovered = DesignCard(isSelected: false, isHovered: true) { Text("悬停卡片") }
        let selected = DesignCard(isSelected: true, isHovered: false) { Text("选中卡片") }
        XCTAssertNotNil(idle)
        XCTAssertNotNil(hovered)
        XCTAssertNotNil(selected)
    }

    func testNoticeBuildsWithAllLevelsAndOptionalAction() {
        for level in NoticeLevel.allCases {
            let notice = StatusNotice(
                level: level,
                title: "标题",
                message: "错误原文照搬，不自行解释。",
                actionTitle: "重试",
                action: {}
            )
            XCTAssertNotNil(notice)
            let passive = StatusNotice(level: level, message: "无动作")
            XCTAssertNotNil(passive)
        }
    }

    func testUnavailableStateBuildsWithOptionalActionAndMessage() {
        let full = UnavailableState(
            systemImage: "tray",
            title: "这个范围没有消息",
            message: "消息进来后，AI 会把它们分到这里。",
            actionTitle: "刷新",
            action: {}
        )
        let minimal = UnavailableState(systemImage: "tray", title: "没有数据")
        XCTAssertNotNil(full)
        XCTAssertNotNil(minimal)
    }

    func testStatusDotBuildsWithAllLevels() {
        for level in NoticeLevel.allCases {
            XCTAssertNotNil(DesignStatusDot(level: level))
        }
    }
}
