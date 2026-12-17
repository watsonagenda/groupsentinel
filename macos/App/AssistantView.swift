import SwiftUI
import QunshaoEngine
import QunshaoDesign

/// 助理的独立入口：不携带任何本地默认上下文；是否给样本由用户选择。
struct AssistantView: View {
    @ObservedObject var model: EngineViewModel

    @State private var explanation = ""
    @State private var result: AssistantDraftResponse?
    @State private var busy = false
    @State private var errorText: String?
    @State private var notice: String?
    @State private var hasResult = false

    var body: some View {
        VStack(spacing: 0) {
            if let message = errorText {
                let canRetry = !busy
                    && !explanation.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                StatusNotice(
                    level: .danger,
                    title: "整理失败",
                    message: message,
                    actionTitle: canRetry ? "重试" : nil,
                    action: canRetry ? { Task { await submit() } } : nil
                )
                .padding(.horizontal, Spacing.l)
                .padding(.vertical, Spacing.m)
                Divider()
            }
            ScrollView {
                VStack(alignment: .leading, spacing: Spacing.l) {
                    if let notice {
                        StatusNotice(
                            level: .success,
                            message: notice,
                            actionTitle: "知道了",
                            action: { self.notice = nil }
                        )
                    }
                    composePanel
                    if let result {
                        if !result.reply.isEmpty {
                            replyPanel(result.reply)
                        }
                        proposalsPanel(result)
                        if !result.disclaimer.isEmpty {
                            Text(result.disclaimer)
                                .font(TypographyRole.caption.font)
                                .foregroundStyle(DesignColor.textSecondary)
                                .textSelection(.enabled)
                                .frame(maxWidth: .infinity, alignment: .leading)
                        }
                    } else if busy {
                        UnavailableState(
                            systemImage: "bubble.left.and.text.bubble.right",
                            title: "正在整理…",
                            message: "模型整理中，最长可能需要 2 分钟。"
                        )
                    } else if !hasResult {
                        UnavailableState(
                            systemImage: "text.append",
                            title: "还没有提案",
                            message: "把复杂的情况讲清楚，模型会整理成规则提案；提案只保存为停用草稿，不会发送任何消息。"
                        )
                    }
                }
                .padding(Spacing.l)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .navigationTitle("助理")
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                Button {
                    notice = nil
                    Task { await submit() }
                } label: {
                    Image(systemName: "wand.and.stars")
                }
                .help("重新整理")
                .accessibilityLabel("重新整理")
                .disabled(busy || explanation.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            }
        }
    }

    private var composePanel: some View {
        DesignCard {
            VStack(alignment: .leading, spacing: Spacing.m) {
                Text("规则助理")
                    .font(TypographyRole.heading.font)
                    .foregroundStyle(DesignColor.text)
                Text("把复杂的情况讲清楚。模型整理成规则提案；提案只保存为停用草稿，不会发送任何消息。")
                    .font(TypographyRole.caption.font)
                    .foregroundStyle(DesignColor.textSecondary)
                TextEditor(text: $explanation)
                    .font(TypographyRole.body.font)
                    .frame(minHeight: 130)
                    .overlay(alignment: .topLeading) {
                        if explanation.isEmpty {
                            Text("例如：\n「淘宝客的群我基本不看，但里面出现『内部价』『返利』并带链接时，我会看一眼是不是自己要买的东西；纯口令和盖楼直接忽略。」")
                                .font(TypographyRole.body.font)
                                .foregroundStyle(DesignColor.textTertiary)
                                .padding(Spacing.s)
                                .allowsHitTesting(false)
                        }
                    }
                HStack(spacing: Spacing.s) {
                    Button("整理成规则") { Task { await submit() } }
                        .disabled(busy || explanation.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                    if busy {
                        Text("模型整理中，最长可能需要 2 分钟…")
                            .font(TypographyRole.caption.font)
                            .foregroundStyle(DesignColor.textSecondary)
                    }
                }
            }
        }
    }

    private func replyPanel(_ reply: String) -> some View {
        DesignCard {
            VStack(alignment: .leading, spacing: Spacing.m) {
                Text("模型回复")
                    .font(TypographyRole.heading.font)
                    .foregroundStyle(DesignColor.text)
                Text(reply)
                    .font(TypographyRole.body.font)
                    .foregroundStyle(DesignColor.text)
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
    }

    private func proposalsPanel(_ result: AssistantDraftResponse) -> some View {
        DesignCard {
            VStack(alignment: .leading, spacing: Spacing.m) {
                Text("提案（\(result.proposals.count)）")
                    .font(TypographyRole.heading.font.monospacedDigit())
                    .foregroundStyle(DesignColor.text)
                if result.proposals.isEmpty {
                    Text("这次没有提案。")
                        .font(TypographyRole.body.font)
                        .foregroundStyle(DesignColor.textSecondary)
                }
                ForEach(result.proposals) { proposal in
                    DraftProposalRow(rule: proposal)
                }
            }
        }
    }

    private func submit() async {
        busy = true
        defer { busy = false }
        errorText = nil
        do {
            result = try await model.assistantDraft(explanation: explanation)
            hasResult = true
        } catch {
            errorText = error.localizedDescription
        }
    }
}

private struct DraftProposalRow: View {
    let rule: RuleRecord

    var body: some View {
        VStack(alignment: .leading, spacing: Spacing.xs) {
            HStack(spacing: Spacing.s) {
                Text(RuleKindText.name(rule.kind))
                    .font(TypographyRole.caption.font.weight(.semibold))
                    .padding(.horizontal, Spacing.s)
                    .padding(.vertical, 1)
                    .background(Capsule().fill(NoticeLevel.info.color.opacity(0.10)))
                Text(rule.title.isEmpty ? rule.pattern : rule.title)
                    .font(TypographyRole.body.font.weight(.medium))
                    .foregroundStyle(DesignColor.text)
                Text("停用草稿")
                    .font(TypographyRole.caption.font)
                    .foregroundStyle(DesignColor.textSecondary)
            }
            if !rule.description.isEmpty {
                Text(rule.description)
                    .font(TypographyRole.caption.font)
                    .foregroundStyle(DesignColor.text)
            }
            if !rule.condition.isEmpty {
                Text("条件：\(rule.condition)")
                    .font(TypographyRole.caption.font)
                    .foregroundStyle(DesignColor.textSecondary)
            }
            if !rule.exception.isEmpty {
                Text("例外：\(rule.exception)")
                    .font(TypographyRole.caption.font)
                    .foregroundStyle(DesignColor.textSecondary)
            }
            if !rule.pattern.isEmpty {
                Text("正则：\(rule.pattern)")
                    .font(TypographyRole.mono.font)
                    .foregroundStyle(DesignColor.text)
                    .textSelection(.enabled)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}
