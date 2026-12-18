import XCTest
@testable import QunshaoDesign

final class DesignTargetBoundaryTests: XCTestCase {
    func testDesignTargetExposesTokenNamespace() {
        XCTAssertEqual(Spacing.l, 16)
    }

    func testDesignLayerDoesNotImportEngine() throws {
        let sources = try DesignTargetBoundaryTests.designSources()
        XCTAssertFalse(sources.isEmpty, "Design 源码扫描失败，测试本身失效")
        XCTAssertFalse(sources.contains("import QunshaoEngine"), "Design 不得依赖 Engine")
    }

    private static func designSources() throws -> String {
        var url = URL(fileURLWithPath: #filePath)
        for _ in 0..<3 { url = url.deletingLastPathComponent() }
        let design = url.appendingPathComponent("Design")
        let files = try FileManager.default.contentsOfDirectory(at: design, includingPropertiesForKeys: nil)
            .filter { $0.pathExtension == "swift" }
        return try files.map { try String(contentsOf: $0, encoding: .utf8) }.joined(separator: "\n")
    }
}
