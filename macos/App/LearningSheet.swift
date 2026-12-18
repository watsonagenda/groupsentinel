import SwiftUI
import QunshaoEngine
import QunshaoDesign

/// 把原来的训练、分析、采纳流程收进同一个 sheet，避免侧边栏继续膨胀。
struct LearningSheet: View {
    @ObservedObject var model: EngineViewModel
    @Environment(\.dismiss) private var dismiss
    @State private var stage: Stage = .training
    @State private var analysisPolling = AnalysisPollingState()

    enum Stage: String, CaseIterable, Identifiable {
        case training
        case analysis

        var id: String { rawValue }

        var title: String {
            switch self {
            case .training: return "1 · 采样与纠正"
            case .analysis: return "2 · 分析与采纳"
            }
        }
    }

    var body: some View {
        NavigationStack {
            VStack(spacing: 0) {
                HStack(alignment: .top, spacing: Spacing.m) {
                    VStack(alignment: .leading, spacing: Spacing.xs) {
                        Text("从你的纠正中学习")
                            .font(TypographyRole.title.font)
                            .foregroundStyle(DesignColor.text)
                        Text("采样、逐条确认、分析草稿和采纳都在这里完成；采样期间绝不外发。")
                            .font(TypographyRole.caption.font)
                            .foregroundStyle(DesignColor.textSecondary)
                    }
                    Spacer()
                    Button("完成") { dismiss() }
                        .keyboardShortcut(.cancelAction)
                }
                .padding(.horizontal, Spacing.xxl)
                .padding(.vertical, Spacing.xl)

                Picker("学习阶段", selection: $stage) {
                    ForEach(Stage.allCases) { item in
                        Text(item.title).tag(item)
                    }
                }
                .pickerStyle(.segmented)
                .labelsHidden()
                .padding(.horizontal, Spacing.xxl)
                .padding(.bottom, Spacing.m)

                Divider()

                Group {
                    switch stage {
                    case .training:
                        TrainingView(model: model) { ack in
                            analysisPolling.startAccepted(ack)
                            stage = .analysis
                        }
                    case .analysis:
                        AnalysisView(model: model, polling: $analysisPolling)
                    }
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .frame(minWidth: 820, minHeight: 640)
    }
}
