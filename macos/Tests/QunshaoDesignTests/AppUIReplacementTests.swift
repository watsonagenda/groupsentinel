import XCTest

final class AppUIReplacementTests: XCTestCase {
    func testAppViewsUseDesignTokensOnly() throws {
        let sources = try Self.appSources()
        XCTAssertFalse(sources.isEmpty, "App 源码扫描失败，测试本身失效")

        for forbidden in [
            ".font(.system(size:",
            "Color.blue", "Color.green", "Color.orange", "Color.red",
            "Color.yellow", "Color.gray", "Color.black", "Color.white",
            "Color(nsColor:", "Color.secondary"
        ] {
            XCTAssertFalse(sources.contains(forbidden), "App 必须使用 DesignColor / 语义 foregroundStyle：\(forbidden)")
        }

        for pattern in [
            "cornerRadius: (?:[3-9]|[0-9][0-9]+)",
            "padding\\((?:\\.[a-zA-Z]+, )?(?:[3-9]|[0-9][0-9]+)\\)",
            "spacing: (?:[3-9]|[0-9][0-9]+)",
            "minLength: (?:[3-9]|[0-9][0-9]+)"
        ] {
            let regex = try NSRegularExpression(pattern: pattern)
            let range = NSRange(sources.startIndex..., in: sources)
            XCTAssertEqual(regex.firstMatch(in: sources, range: range), nil, "发现硬编码布局数值：\(pattern)")
        }
    }

    private static func appSources() throws -> String {
        var url = URL(fileURLWithPath: #filePath)
        for _ in 0..<4 { url = url.deletingLastPathComponent() }
        let app = url.appendingPathComponent("App")
        let files = try FileManager.default.contentsOfDirectory(at: app, includingPropertiesForKeys: nil)
            .filter { $0.pathExtension == "swift" }
        return try files.map { try String(contentsOf: $0, encoding: .utf8) }.joined(separator: "\n")
    }
}
