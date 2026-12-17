import SwiftUI
import XCTest
@testable import QunshaoDesign

final class DesignTokensTests: XCTestCase {
    func testSpacingScale() {
        let xs: CGFloat = Spacing.xs
        let s: CGFloat = Spacing.s
        let m: CGFloat = Spacing.m
        let l: CGFloat = Spacing.l
        let xl: CGFloat = Spacing.xl
        let xxl: CGFloat = Spacing.xxl
        XCTAssertEqual(xs, 4)
        XCTAssertEqual(s, 8)
        XCTAssertEqual(m, 12)
        XCTAssertEqual(l, 16)
        XCTAssertEqual(xl, 20)
        XCTAssertEqual(xxl, 24)
    }

    func testRadiusScale() {
        let card: CGFloat = Radius.card
        let control: CGFloat = Radius.control
        let overlay: CGFloat = Radius.overlay
        XCTAssertEqual(card, 10)
        XCTAssertEqual(control, 7)
        XCTAssertEqual(overlay, 14)
    }

    func testLayoutMetrics() {
        XCTAssertEqual(LayoutMetrics.sidebarMinWidth, 200)
        XCTAssertEqual(LayoutMetrics.sidebarIdealWidth, 230)
        XCTAssertEqual(LayoutMetrics.detailMinWidth, 620)
    }

    func testTypographyMapsToSemanticStyles() {
        XCTAssertEqual(TypographyRole.title.textStyle, .title2)
        XCTAssertEqual(TypographyRole.title.weight, .semibold)
        XCTAssertEqual(TypographyRole.heading.textStyle, .headline)
        XCTAssertEqual(TypographyRole.body.textStyle, .body)
        XCTAssertEqual(TypographyRole.caption.textStyle, .caption)
        XCTAssertTrue(TypographyRole.mono.isMonospaced)
        XCTAssertEqual(TypographyRole.display.fixedSize, 44)
    }

    func testMotionDurations() {
        XCTAssertEqual(Motion.snappyDuration, 0.25)
        XCTAssertEqual(Motion.standardDuration, 0.2)
        XCTAssertEqual(Motion.snappy, .snappy(duration: Motion.snappyDuration))
        XCTAssertEqual(Motion.standard, .easeInOut(duration: Motion.standardDuration))
    }

    func testNoticeLevelMapsToSemanticSystemImages() {
        XCTAssertEqual(NoticeLevel.info.systemImage, "info.circle")
        XCTAssertEqual(NoticeLevel.success.systemImage, "checkmark.circle.fill")
        XCTAssertEqual(NoticeLevel.warning.systemImage, "exclamationmark.triangle.fill")
        XCTAssertEqual(NoticeLevel.danger.systemImage, "xmark.octagon.fill")
    }

    func testNoticeLevelColorsUseDesignColorTokens() {
        XCTAssertEqual(NoticeLevel.info.color, DesignColor.accent)
        XCTAssertEqual(NoticeLevel.success.color, DesignColor.success)
        XCTAssertEqual(NoticeLevel.warning.color, DesignColor.warning)
        XCTAssertEqual(NoticeLevel.danger.color, DesignColor.danger)
    }

    func testDesignTokensDoNotContainCustomColors() throws {
        let source = try DesignTokensTests.designSource("Design/DesignTokens.swift")
        for forbidden in ["Color(red:", "Color(hue:", "Color(hex", "RGBColorSpace"] {
            XCTAssertFalse(source.contains(forbidden), "Design 禁止自定义色值：\(forbidden)")
        }
    }

    private static func designSource(_ relative: String) throws -> String {
        var url = URL(fileURLWithPath: #filePath)
        for _ in 0..<3 { url = url.deletingLastPathComponent() }
        return try String(contentsOf: url.appendingPathComponent(relative), encoding: .utf8)
    }
}
