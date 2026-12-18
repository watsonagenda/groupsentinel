import SwiftUI
import QunshaoEngine
import QunshaoDesign

struct RuleCreateSheet: View {
    @ObservedObject var model: EngineViewModel
    let onCreated: () -> Void

    @Environment(\.dismiss) private var dismiss
    @State private var kind = "hint"
    @State private var title = ""
    @State private var ruleDescription = ""
    @State private var condition = ""
    @State private var exception = ""
    @State private var pattern = ""
    @State private var saving = false
    @State private var errorText: String?

    private var canCreate: Bool {
        switch kind {
        case "drop", "keep":
            return !pattern.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        case "hint":
            return !title.isEmpty || !ruleDescription.isEmpty || !condition.isEmpty
        default:
            return false
        }
    }

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: Spacing.m) {
                VStack(alignment: .leading, spacing: Spacing.xs) {
                    Text("新建规则")
                        .font(TypographyRole.title.font)
                        .foregroundStyle(DesignColor.text)
                    Text("新规则创建后立即启用；删除、停用和回放都在规则列表中完成。")
                        .font(TypographyRole.caption.font)
                        .foregroundStyle(DesignColor.textSecondary)
                }
                Spacer()
                Button("取消") { dismiss() }
                    .disabled(saving)
            }
            .padding(.horizontal, Spacing.xxl)
            .padding(.vertical, Spacing.xl)

            Divider()

            Form {
                if let errorText {
                    Section {
                        StatusNotice(level: .danger, message: errorText)
                    }
                }

                Section {
                    Picker("规则类型", selection: $kind) {
                        Text("提示（自然语言条件，优先用这种）").tag("hint")
                        Text("丢弃（正则命中直接忽略）").tag("drop")
                        Text("关注（正则命中直接送模型）").tag("keep")
                    }
                    .pickerStyle(.radioGroup)
                    TextField("标题", text: $title, prompt: Text("例如「秒杀里的好东西」"))
                    TextField("规则描述", text: $ruleDescription)
                    TextField(
                        "触发条件",
                        text: $condition,
                        prompt: Text("例如：出现「限量」「秒杀」")
                    )
                    TextField(
                        "例外情况",
                        text: $exception,
                        prompt: Text("例如：纯广告刷屏除外")
                    )
                    if kind == "drop" || kind == "keep" {
                        TextField(
                            "Go 正则",
                            text: $pattern,
                            prompt: Text("例如：限量|秒杀")
                        )
                    }
                } header: {
                    Text("规则内容")
                        .font(TypographyRole.heading.font)
                }

                Section {
                    HStack {
                        Spacer()
                        Button(saving ? "正在创建…" : "创建并启用") {
                            Task { await create() }
                        }
                        .buttonStyle(.borderedProminent)
                        .disabled(saving || !canCreate)
                    }
                }
            }
            .formStyle(.grouped)
        }
        .frame(width: 620, height: 560)
    }

    private func create() async {
        saving = true
        defer { saving = false }
        do {
            _ = try await model.createRule(
                RuleCreateRequest(
                    kind: kind,
                    title: title,
                    description: ruleDescription,
                    condition: condition,
                    exception: exception,
                    pattern: pattern
                )
            )
            errorText = nil
            onCreated()
            dismiss()
        } catch {
            errorText = error.localizedDescription
        }
    }
}
