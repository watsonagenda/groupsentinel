import SwiftUI
import QunshaoEngine

/// 独立日报页：预览由服务端生成，壳不聚合消息。
struct DigestView: View {
    @ObservedObject var model: EngineViewModel
    @State private var hours = 24
    @State private var digest: DigestPreview?
    @State private var loading = false
    @State private var errorText: String?

    private var failure: LoadFailurePresentation {
        LoadFailurePresentation(hasData: digest != nil, message: errorText)
    }

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 12) {
                Text("日报").font(.headline)
                Spacer()
                Picker("范围", selection: $hours) {
                    Text("24 小时").tag(24)
                    Text("7 天").tag(24 * 7)
                    Text("30 天").tag(24 * 30)
                }
                .pickerStyle(.segmented)
                .fixedSize()
                Button("刷新") { Task { await load() } }
                    .disabled(loading)
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 10)
            Divider()
            if let digest {
                if let message = failure.inlineMessage {
                    RefreshErrorBanner(message: message) { Task { await load() } }
                    Divider()
                }
                ScrollView {
                    Text(digest.text.isEmpty ? "这个范围还没有日报内容。" : digest.text)
                        .font(.callout)
                        .textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(20)
                }
                .background(Color(nsColor: .controlBackgroundColor))
            } else if let message = failure.blockingMessage {
                errorState(message)
            } else {
                ProgressView("正在生成日报预览…")
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .task(id: hours) { await load() }
        .onReceive(NotificationCenter.default.publisher(for: .qunshaoEngineReady)) { _ in
            Task { await load() }
        }
    }

    private func load() async {
        loading = true
        defer { loading = false }
        do {
            digest = try await model.getDigestPreview(hours: hours)
            errorText = nil
        } catch {
            errorText = error.localizedDescription
        }
    }

    private func errorState(_ message: String) -> some View {
        VStack(spacing: 8) {
            Text("日报没能取到数据").font(.headline)
            Text(message).font(.footnote).foregroundStyle(.secondary)
            Button("重试") { Task { await load() } }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}
