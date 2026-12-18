import SwiftUI

public enum Spacing {
    public static let xs: CGFloat = 4
    public static let s: CGFloat = 8
    public static let m: CGFloat = 12
    public static let l: CGFloat = 16
    public static let xl: CGFloat = 20
    public static let xxl: CGFloat = 24
}

public enum Radius {
    public static let card: CGFloat = 10
    public static let control: CGFloat = 7
    public static let overlay: CGFloat = 14
}

public enum LayoutMetrics {
    public static let sidebarMinWidth: CGFloat = 200
    public static let sidebarIdealWidth: CGFloat = 230
    public static let detailMinWidth: CGFloat = 620
    public static let labelColumnWidth: CGFloat = 72
}

public enum TypographyRole: String, CaseIterable, Sendable {
    case title, heading, body, caption, mono, display

    public var textStyle: Font.TextStyle {
        switch self {
        case .title: return .title2
        case .heading: return .headline
        case .body, .mono, .display: return .body
        case .caption: return .caption
        }
    }

    public var weight: Font.Weight {
        switch self {
        case .title, .heading, .display: return .semibold
        default: return .regular
        }
    }

    public var isMonospaced: Bool { self == .mono }

    public var fixedSize: CGFloat? {
        switch self {
        case .display: return 44
        default: return nil
        }
    }

    public var font: Font {
        let base = Font.system(textStyle, design: .default).weight(weight)
        if isMonospaced { return base.monospaced() }
        if let fixedSize { return .system(size: fixedSize, weight: weight) }
        return base
    }
}

public enum DesignColor {
    public static let text = Color(.labelColor)
    public static let textSecondary = Color(.secondaryLabelColor)
    public static let textTertiary = Color(.tertiaryLabelColor)
    public static let surface = Color(.controlBackgroundColor)
    public static let window = Color(.windowBackgroundColor)
    public static let separator = Color(.separatorColor)
    public static let selected = Color(.selectedControlColor)
    public static let accent = Color.accentColor
    public static let onAccent = Color(nsColor: .white)
    public static let success = Color(nsColor: .systemGreen)
    public static let warning = Color(nsColor: .systemOrange)
    public static let danger = Color(nsColor: .systemRed)
    public static let laneForward = Color(nsColor: .systemOrange)
    public static let laneDigest = Color(nsColor: .systemBlue)
    public static let laneDeferred = Color(nsColor: .systemPurple)
    public static let laneIgnored = Color(nsColor: .systemGray)
    public static let shadow = Color(nsColor: .shadowColor)
}

public enum Motion {
    public static let snappyDuration: Double = 0.25
    public static let standardDuration: Double = 0.2
    public static let snappy: Animation = .snappy(duration: snappyDuration)
    public static let standard: Animation = .easeInOut(duration: standardDuration)
}

public enum NoticeLevel: String, CaseIterable, Sendable {
    case info, success, warning, danger

    public var systemImage: String {
        switch self {
        case .info: return "info.circle"
        case .success: return "checkmark.circle.fill"
        case .warning: return "exclamationmark.triangle.fill"
        case .danger: return "xmark.octagon.fill"
        }
    }

    public var color: Color {
        switch self {
        case .info: return DesignColor.accent
        case .success: return DesignColor.success
        case .warning: return DesignColor.warning
        case .danger: return DesignColor.danger
        }
    }
}
