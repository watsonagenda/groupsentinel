import SwiftUI
import QunshaoEngine
import QunshaoDesign

/// 独立日报页：预览由服务端生成，壳不聚合消息。
struct DigestView: View {
    @ObservedObject var model: EngineViewModel
    @State private var scope: DigestPreviewScope = .day
    @State private var digest: DigestPreview?
    @State private var loading = false
    @State private var errorText: String?

    private var failure: LoadFailurePresentation {
        LoadFailurePresentation(hasData: digest != nil, message: errorText)
    }

    var body: some View {
        VStack(spacing: 0) {
            if let digest {
                if let message = failure.inlineMessage {
                    RefreshErrorBanner(message: message) { Task { await load() } }
                    Divider()
                }
                if digest.text.isEmpty {
                    emptyState
                } else {
                    ScrollView {
                        Text(digest.text)
                            .font(TypographyRole.body.font)
                            .foregroundStyle(DesignColor.text)
                            .textSelection(.enabled)
                            .frame(maxWidth: 720, alignment: .leading)
                            .padding(.horizontal, Spacing.xxl)
                            .padding(.vertical, Spacing.xl)
                    }
                    .frame(maxWidth: .infinity)
                }
            } else if let message = failure.blockingMessage {
                errorState(message)
            } else {
                ProgressView("正在生成日报预览…")
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .task(id: scope) { await load() }
        .onReceive(NotificationCenter.default.publisher(for: .qunshaoEngineReady)) { _ in
            Task { await load() }
        }
        .navigationTitle("日报")
        .toolbar {
            ToolbarItemGroup(placement: .primaryAction) {
                Picker("范围", selection: $scope) {
                    ForEach(DigestPreviewScope.allCases) { option in
                        Text(option.title).tag(option)
                    }
                }
                .pickerStyle(.segmented)
                .labelsHidden()
                .fixedSize()

                Button {
                    Task { await load() }
                } label: {
                    Image(systemName: "arrow.clockwise")
                }
                .help("刷新日报")
                .accessibilityLabel("刷新日报")
                .disabled(loading)
            }
        }
    }

    private func load() async {
        loading = true
        defer { loading = false }
        do {
            digest = try await model.getDigestPreview(hours: scope.rawValue)
            errorText = nil
        } catch {
            errorText = error.localizedDescription
        }
    }

    private func errorState(_ message: String) -> some View {
        UnavailableState(
            systemImage: "wifi.exclamationmark",
            title: "日报没能取到数据",
            message: message,
            actionTitle: "重试",
            action: { Task { await load() } }
        )
    }

    private var emptyState: some View {
        UnavailableState(
            systemImage: "doc.text",
            title: "这个范围还没有日报内容",
            message: "生成后可在此预览。",
            actionTitle: "刷新",
            action: { Task { await load() } }
        )
    }
}
