import SwiftUI
import QunshaoEngine

/// 助理的独立入口：不携带任何本地默认上下文；是否给样本由用户选择。
struct AssistantView: View {
    @ObservedObject var model: EngineViewModel

    @State private var explanation = ""
    @State private var result: AssistantDraftResponse?
    @State private var busy = false
    @State private var errorText: String?

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                if let errorText {
                    Label(errorText, systemImage: "exclamationmark.triangle.fill")
                        .foregroundStyle(.red)
                }
                GroupBox(label: Text("规则助理")) {
                    VStack(alignment: .leading, spacing: 12) {
                        Text("把复杂的情况讲清楚。模型整理成规则提案；提案只保存为停用草稿，不会发送任何消息。")
                            .font(.callout)
                            .foregroundStyle(.secondary)
                        TextEditor(text: $explanation)
                            .font(.callout)
                            .frame(minHeight: 130)
                            .overlay(alignment: .topLeading) {
                                if explanation.isEmpty {
                                    Text("例如：\n「淘宝客的群我基本不看，但里面出现『内部价』『返利』并带链接时，我会看一眼是不是自己要买的东西；纯口令和盖楼直接忽略。」")
                                        .font(.callout)
                                        .foregroundStyle(.tertiary)
                                        .padding(8)
                                        .allowsHitTesting(false)
                                }
                            }
                        HStack {
                            Button("整理成规则") { Task { await submit() } }
                                .disabled(busy || explanation.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                            if busy {
                                Text("模型整理中，最长可能需要 2 分钟…")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                        }
                    }
                    .padding(8)
                }

                if let result {
                    if !result.reply.isEmpty {
                        GroupBox(label: Text("模型回复")) {
                            Text(result.reply)
                                .font(.callout)
                                .textSelection(.enabled)
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .padding(8)
                        }
                    }
                    GroupBox(label: Text("提案（\(result.proposals.count)）")) {
                        VStack(alignment: .leading, spacing: 10) {
                            ForEach(result.proposals) { proposal in
                                DraftProposalRow(rule: proposal)
                            }
                            if result.proposals.isEmpty {
                                Text("这次没有提案。")
                                    .foregroundStyle(.secondary)
                            }
                            if !result.disclaimer.isEmpty {
                                Text(result.disclaimer)
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                        }
                        .padding(8)
                    }
                }
            }
            .padding(16)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    private func submit() async {
        busy = true
        defer { busy = false }
        do {
            result = try await model.assistantDraft(explanation: explanation)
            errorText = nil
        } catch {
            errorText = error.localizedDescription
        }
    }
}

private struct DraftProposalRow: View {
    let rule: RuleRecord

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 6) {
                Text(RuleKindText.name(rule.kind))
                    .font(.caption2.weight(.semibold))
                    .padding(.horizontal, 6)
                    .padding(.vertical, 1)
                    .background(Color.blue.opacity(0.12))
                    .clipShape(Capsule())
                Text(rule.title.isEmpty ? rule.pattern : rule.title)
                    .font(.callout.weight(.medium))
                Text("停用草稿")
                    .font(.caption2)
                    .foregroundStyle(.secondary)
            }
            if !rule.description.isEmpty { Text(rule.description).font(.caption) }
            if !rule.condition.isEmpty { Text("条件：\(rule.condition)").font(.caption) }
            if !rule.exception.isEmpty { Text("例外：\(rule.exception)").font(.caption) }
            if !rule.pattern.isEmpty {
                Text("正则：\(rule.pattern)")
                    .font(.caption.monospaced())
                    .textSelection(.enabled)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(8)
        .background(Color(nsColor: .controlBackgroundColor).opacity(0.55))
        .clipShape(RoundedRectangle(cornerRadius: 6))
    }
}
