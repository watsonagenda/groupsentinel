import SwiftUI

public struct DesignCard<Content: View>: View {
    private let isSelected: Bool
    private let isHovered: Bool
    private let content: Content

    public init(
        isSelected: Bool = false,
        isHovered: Bool = false,
        @ViewBuilder content: () -> Content
    ) {
        self.isSelected = isSelected
        self.isHovered = isHovered
        self.content = content()
    }

    public var body: some View {
        content
            .padding(Spacing.m)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(
                RoundedRectangle(cornerRadius: Radius.card)
                    .fill(DesignColor.surface)
            )
            .overlay(
                RoundedRectangle(cornerRadius: Radius.card)
                    .strokeBorder(
                        isSelected ? DesignColor.selected : DesignColor.separator,
                        lineWidth: isSelected ? 2 : 1
                    )
            )
            .shadow(
                color: DesignColor.shadow.opacity(isHovered || isSelected ? 0.12 : 0.06),
                radius: isHovered || isSelected ? 8 : 3,
                x: 0,
                y: isHovered || isSelected ? 3 : 1
            )
    }
}

public struct StatusNotice: View {
    public let level: NoticeLevel
    public let title: String?
    public let message: String
    public let actionTitle: String?
    public let action: (() -> Void)?

    public init(
        level: NoticeLevel,
        title: String? = nil,
        message: String,
        actionTitle: String? = nil,
        action: (() -> Void)? = nil
    ) {
        self.level = level
        self.title = title
        self.message = message
        self.actionTitle = actionTitle
        self.action = action
    }

    public var body: some View {
        HStack(alignment: .top, spacing: Spacing.m) {
            Image(systemName: level.systemImage)
                .foregroundStyle(level.color)
            VStack(alignment: .leading, spacing: Spacing.xs) {
                if let title {
                    Text(title)
                        .font(TypographyRole.heading.font)
                        .foregroundStyle(DesignColor.text)
                }
                Text(message)
                    .font(TypographyRole.caption.font)
                    .foregroundStyle(DesignColor.textSecondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .textSelection(.enabled)
            }
            Spacer(minLength: Spacing.s)
            if let actionTitle, let action {
                Button(actionTitle, action: action)
                    .controlSize(.small)
            }
        }
        .padding(.horizontal, Spacing.l)
        .padding(.vertical, Spacing.m)
        .background(
            RoundedRectangle(cornerRadius: Radius.control)
                .fill(level.color.opacity(0.10))
        )
    }
}

public struct UnavailableState: View {
    public let systemImage: String
    public let title: String
    public let message: String?
    public let actionTitle: String?
    public let action: (() -> Void)?

    public init(
        systemImage: String,
        title: String,
        message: String? = nil,
        actionTitle: String? = nil,
        action: (() -> Void)? = nil
    ) {
        self.systemImage = systemImage
        self.title = title
        self.message = message
        self.actionTitle = actionTitle
        self.action = action
    }

    public var body: some View {
        ContentUnavailableView {
            Label(title, systemImage: systemImage)
        } description: {
            if let message {
                Text(message)
            }
        } actions: {
            if let actionTitle, let action {
                Button(actionTitle, action: action)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

public struct DesignStatusDot: View {
    public let level: NoticeLevel

    public init(level: NoticeLevel) {
        self.level = level
    }

    public var body: some View {
        Circle()
            .fill(level.color)
            .frame(width: 10, height: 10)
            .accessibilityHidden(true)
    }
}
