import XCTest

final class AppUIReplacementTests: XCTestCase {
    func testAppViewsUseDesignTokensOnly() throws {
        let sources = try Self.appSources()
        XCTAssertFalse(sources.isEmpty, "App 源码扫描失败，测试本身失效")

        for forbidden in [
            ".font(.system(size:",
            ".font(.largeTitle",
            ".font(.title",
            ".font(.headline",
            ".font(.subheadline",
            ".font(.body",
            ".font(.footnote",
            ".font(.caption",
            ".font(.callout",
            ".font(.monospaced",
            ".foregroundStyle(.primary)",
            ".foregroundStyle(.secondary)",
            ".foregroundStyle(.tertiary)",
            ".foregroundColor(.primary)",
            ".foregroundColor(.secondary)",
            ".foregroundColor(.tertiary)",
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
        // 不依赖目录层级深度：从测试文件向上找到含 App 源码目录的包根。
        var url = URL(fileURLWithPath: #filePath).deletingLastPathComponent()
        var app = url.appendingPathComponent("App")
        while !FileManager.default.fileExists(atPath: app.path) {
            let parent = url.deletingLastPathComponent()
            if parent.path == url.path {
                throw CocoaError(.fileNoSuchFile, userInfo: [NSFilePathErrorKey: app.path])
            }
            url = parent
            app = url.appendingPathComponent("App")
        }
        let files = try FileManager.default.contentsOfDirectory(at: app, includingPropertiesForKeys: nil)
            .filter { $0.pathExtension == "swift" }
        return try files.map { try String(contentsOf: $0, encoding: .utf8) }.joined(separator: "\n")
    }
}
