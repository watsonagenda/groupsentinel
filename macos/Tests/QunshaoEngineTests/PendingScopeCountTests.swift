import XCTest
@testable import QunshaoApp

final class PendingScopeCountTests: XCTestCase {
    @MainActor
    func testInitialPendingScopeCountIsUnknown() {
        let model = EngineViewModel()

        XCTAssertNil(model.pendingScopeCount)
    }
}
