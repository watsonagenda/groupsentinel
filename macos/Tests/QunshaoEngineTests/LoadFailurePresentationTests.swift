import XCTest
@testable import QunshaoEngine

final class LoadFailurePresentationTests: XCTestCase {
    func testExistingDataKeepsInlineErrorVisible() {
        let presentation = LoadFailurePresentation(hasData: true, message: "服务暂时不可用")

        XCTAssertEqual(presentation.inlineMessage, "服务暂时不可用")
        XCTAssertNil(presentation.blockingMessage)
    }

    func testFirstLoadFailureUsesBlockingError() {
        let presentation = LoadFailurePresentation(hasData: false, message: "服务暂时不可用")

        XCTAssertNil(presentation.inlineMessage)
        XCTAssertEqual(presentation.blockingMessage, "服务暂时不可用")
    }

    func testSuccessfulLoadHasNoErrorPresentation() {
        let presentation = LoadFailurePresentation(hasData: true, message: "  ")

        XCTAssertNil(presentation.inlineMessage)
        XCTAssertNil(presentation.blockingMessage)
    }
}
