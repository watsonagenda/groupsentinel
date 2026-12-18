import XCTest

final class ThreeTabNavigationTests: XCTestCase {
    func testSidebarDeclaresOnlyBoardRulesAndSettings() throws {
        let source = try Self.appSource("QunshaoApp.swift")
        let start = try XCTUnwrap(source.range(of: "enum AppSidebar"))
        let end = try XCTUnwrap(
            source.range(of: "/// 未填齐必填配置时常驻", range: start.upperBound..<source.endIndex)
        )
        let sidebar = String(source[start.lowerBound..<end.lowerBound])

        XCTAssertTrue(sidebar.contains("case board, rules, settings"))
        XCTAssertFalse(sidebar.contains("case deferred"))
        XCTAssertFalse(sidebar.contains("case digest"))
        XCTAssertFalse(sidebar.contains("case training"))
        XCTAssertFalse(sidebar.contains("case analysis"))
        XCTAssertFalse(sidebar.contains("case assistant"))
        XCTAssertFalse(sidebar.contains("case engine"))
        XCTAssertFalse(sidebar.contains("monitorGroup"))
        XCTAssertFalse(sidebar.contains("tuningGroup"))
        XCTAssertFalse(sidebar.contains("systemGroup"))
        XCTAssertTrue(source.contains("ForEach(AppSidebar.allCases)"))
    }

    func testBoardHostsChipsAndDigestSheetWithoutLayoutSwitch() throws {
        let source = try Self.appSource("BoardView.swift")

        XCTAssertTrue(source.contains("BoardFilter.allCases"))
        XCTAssertTrue(source.contains("BoardFilterChip"))
        XCTAssertTrue(source.contains("showDigest"))
        XCTAssertTrue(source.contains(".sheet(isPresented: $showDigest)"))
        XCTAssertTrue(source.contains("DigestView(model: model)"))
        XCTAssertFalse(source.contains("BoardLayout"))
        XCTAssertFalse(source.contains("HorizontalBoardLanes"))
    }

    func testDeferredCardsKeepFullTextInsideBoard() throws {
        let source = try Self.appSource("BoardView.swift")

        XCTAssertTrue(source.contains(".lineLimit(card.lane == .deferred ? nil : 4)"))
    }

    func testBoardCardRowUsesCheckboxWithoutCardLevelTap() throws {
        let source = try Self.appSource("BoardView.swift")
        let start = try XCTUnwrap(source.range(of: "struct BoardCardRow: View {"))
        let end = try XCTUnwrap(
            source.range(of: "private extension Lane {", range: start.upperBound..<source.endIndex)
        )
        let row = String(source[start.lowerBound..<end.lowerBound])

        XCTAssertFalse(row.contains(".onTapGesture"))
        XCTAssertTrue(row.contains("Toggle(\"\", isOn: Binding(get: { selected }, set: { _ in onToggle() }))"))
        XCTAssertEqual(row.components(separatedBy: ".textSelection(.enabled)").count - 1, 2)
    }

    func testBoardLoadSetsPendingOnlyForMatchingScope() throws {
        let source = try Self.appSource("BoardView.swift")
        let start = try XCTUnwrap(source.range(of: "private func load() async {"))
        let end = try XCTUnwrap(
            source.range(of: "private func loadStats() async {", range: start.upperBound..<source.endIndex)
        )
        let load = String(source[start.lowerBound..<end.lowerBound])

        let guardRange = try XCTUnwrap(load.range(of: "guard stats.scopeHours == scopeHours else { return }"))
        let setRange = try XCTUnwrap(load.range(of: "model.setPendingScopeCount(stats.uncertainPending)"))
        XCTAssertLessThan(guardRange.lowerBound, setRange.lowerBound)
        XCTAssertTrue(load.contains("model.setPendingScopeCount(nil)"))
    }

    func testSidebarBadgeUsesBoardScopedPending() throws {
        let source = try Self.appSource("QunshaoApp.swift")
        let start = try XCTUnwrap(source.range(of: "private func sidebarRow(_ item: AppSidebar) -> some View {"))
        let end = try XCTUnwrap(source.range(of: "@ViewBuilder", range: start.upperBound..<source.endIndex))
        let sidebar = String(source[start.lowerBound..<end.lowerBound])

        XCTAssertTrue(sidebar.contains("model.pendingScopeCount"))
        XCTAssertFalse(sidebar.contains("if let pending = model.pending,"))
        XCTAssertTrue(sidebar.contains("条当前范围内待定"))
    }

    func testRefreshButtonsExposeAccessibilityLabels() throws {
        for name in [
            "BoardView.swift", "ContentView.swift", "DigestView.swift",
            "RulesView.swift", "TrainingView.swift", "AnalysisView.swift",
        ] {
            let source = try Self.appSource(name)
            let helps = source.components(separatedBy: ".help(\"刷新").count - 1
            let labels = source.components(separatedBy: ".accessibilityLabel(\"刷新").count - 1

            XCTAssertGreaterThan(helps, 0, "\(name) 找不到刷新按钮，测试本身失效")
            XCTAssertEqual(helps, labels, "\(name) 的刷新按钮缺少可访问标签")
        }
    }

    func testDigestSheetOnlyOffersServerSupportedScopes() throws {
        let source = try Self.appSource("DigestView.swift")

        XCTAssertTrue(source.contains("ForEach(DigestPreviewScope.allCases)"))
        XCTAssertFalse(source.contains("30 天"))
    }

    func testRulesHostsProfileRulesLearningAndAssistant() throws {
        let source = try Self.appSource("RulesView.swift")

        XCTAssertTrue(source.contains(".navigationTitle(\"规则\")"))
        XCTAssertTrue(source.contains("个人画像"))
        XCTAssertTrue(source.contains("规则列表"))
        XCTAssertTrue(source.contains("从你的纠正中学习"))
        XCTAssertTrue(source.contains("规则助理"))
        XCTAssertTrue(source.contains("LearningSheet(model: model)"))
        XCTAssertTrue(source.contains("RuleCreateSheet(model: model)"))
        XCTAssertTrue(source.contains("AssistantProposalRow"))
        XCTAssertFalse(source.contains("RuleDraftRow("))
        XCTAssertTrue(source.contains("await refreshRules()"))
    }

    func testLearningSheetCarriesPollingStateAcrossStages() throws {
        let sheet = try Self.appSource("LearningSheet.swift")
        let training = try Self.appSource("TrainingView.swift")
        let analysis = try Self.appSource("AnalysisView.swift")

        XCTAssertTrue(sheet.contains("@State private var analysisPolling = AnalysisPollingState()"))
        XCTAssertTrue(sheet.contains("TrainingView(model: model) { ack in"))
        XCTAssertTrue(sheet.contains("analysisPolling.startAccepted(ack)"))
        XCTAssertTrue(sheet.contains("AnalysisView(model: model, polling: $analysisPolling)"))
        XCTAssertTrue(training.contains("@State private var polling = TrainingPollingState()"))
        XCTAssertTrue(training.contains("polling.refreshFailed()"))
        XCTAssertTrue(training.contains("if polling.needsPolling {"))
        XCTAssertTrue(analysis.contains("@Binding var polling: AnalysisPollingState"))
        XCTAssertTrue(analysis.contains("polling.startAccepted(ack)"))
        XCTAssertTrue(analysis.contains("polling.refreshFailed()"))
        XCTAssertTrue(analysis.contains("if needsPolling {"))
    }

    func testSettingsHostsEngineAndModelWithoutDuplicateProfileEditor() throws {
        let settings = try Self.appSource("SettingsView.swift")
        let engine = try Self.appSource("ContentView.swift")

        XCTAssertTrue(settings.contains("ContentView(model: model)"))
        XCTAssertTrue(settings.contains("模型服务"))
        XCTAssertFalse(settings.contains("个人画像"))
        XCTAssertFalse(settings.contains("清空生成画像"))
        XCTAssertTrue(engine.contains("重启引擎"))
        XCTAssertTrue(engine.contains("配置目录"))
        XCTAssertTrue(engine.contains("engineLogExists"))
        XCTAssertTrue(settings.contains("addingConfirmation"))
        XCTAssertFalse(settings.contains("confirmSink = true"))
        XCTAssertFalse(settings.contains("confirmDryRun = true"))
    }

    private static func appSource(_ name: String) throws -> String {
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
        return try String(contentsOf: app.appendingPathComponent(name), encoding: .utf8)
    }
}
