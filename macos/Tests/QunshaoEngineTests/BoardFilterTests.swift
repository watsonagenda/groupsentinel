import XCTest
@testable import QunshaoEngine

final class BoardFilterTests: XCTestCase {
    func testBoardFiltersExposeExpectedOrderAndTitles() {
        XCTAssertEqual(BoardFilter.allCases, [.all, .forward, .digest, .deferred, .ignore])
        XCTAssertEqual(
            BoardFilter.allCases.map(\.title),
            ["全部", "立刻转发", "进日报", "待定", "忽略"]
        )
    }

    func testAllFilterIncludesEveryLane() {
        for lane in Lane.allCases {
            XCTAssertTrue(BoardFilter.all.includes(lane))
        }
    }

    func testSpecificFilterIncludesOnlyItsLane() {
        let expected: [(BoardFilter, Lane)] = [
            (.forward, .forward),
            (.digest, .digest),
            (.deferred, .deferred),
            (.ignore, .ignore)
        ]

        for (filter, selectedLane) in expected {
            for lane in Lane.allCases {
                XCTAssertEqual(filter.includes(lane), lane == selectedLane)
            }
        }
    }
}
