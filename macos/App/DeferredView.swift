import SwiftUI
import QunshaoEngine

/// 独立待定页：直接读取服务端 `/cards?lane=defer`，不做本地二次筛选。
struct DeferredView: View {
    @ObservedObject var model: EngineViewModel
    @State private var response: CardsResponse?
    @State private var loading = false
    @State private var errorText: String?

    private var failure: LoadFailurePresentation {
        LoadFailurePresentation(hasData: response != nil, message: errorText)
    }

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 12) {
                Text("待定").font(.headline)
                Text("模型拿不准的消息在这里等待人工裁决。")
                    .font(.footnote)
                    .foregroundStyle(.secondary)
                Spacer()
                Button("刷新") { Task { await load() } }
                    .disabled(loading)
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 10)
            Divider()
            if let response {
                if let message = failure.inlineMessage {
                    RefreshErrorBanner(message: message) { Task { await load() } }
                    Divider()
                }
                List(response.cards) { card in
                    PendingCardRow(card: card) { lane in
                        Task {
                            do {
                                _ = try await model.postReview(seq: card.seq, lane: lane)
                                errorText = nil
                                await load()
                            } catch { errorText = error.localizedDescription }
                        }
                    }
                    .listRowBackground(Color(nsColor: .controlBackgroundColor))
                }
                .listStyle(.inset)
            } else if let message = failure.blockingMessage {
                errorState(message)
            } else {
                loadingState()
            }
        }
        .task { await load() }
        .onReceive(NotificationCenter.default.publisher(for: .qunshaoEngineReady)) { _ in
            Task { await load() }
        }
    }

    private func load() async {
        loading = true
        defer { loading = false }
        do {
            response = try await model.getDeferredCards()
            errorText = nil
        } catch {
            errorText = error.localizedDescription
        }
    }

    private func loadingState() -> some View {
        ProgressView("正在读取待定消息…")
            .frame(maxWidth: .infinity, maxHeight: .infinity)
    }

    private func errorState(_ message: String) -> some View {
        VStack(spacing: 8) {
            Text("待定页没能取到数据").font(.headline)
            Text(message).font(.footnote).foregroundStyle(.secondary)
            Button("重试") { Task { await load() } }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

private struct PendingCardRow: View {
    let card: Card
    let onReview: (Lane) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text("#\(card.seq)").font(.caption.weight(.semibold)).foregroundStyle(.secondary)
                if card.uncertain {
                    Text("模型拿不准").font(.caption2).foregroundStyle(.orange)
                }
                Spacer()
                Picker("改判", selection: Binding(
                    get: { card.lane },
                    set: { newLane in onReview(newLane) }
                )) {
                    ForEach(BoardModel.laneOrder, id: \.self) { lane in
                        Text(LaneText.name(lane)).tag(lane)
                    }
                }
                .labelsHidden()
                .fixedSize()
            }
            Text(card.text).font(.callout).textSelection(.enabled)
            if let reason = card.reason, !reason.isEmpty {
                Text("理由：\(reason)").font(.caption).foregroundStyle(.secondary).textSelection(.enabled)
            }
        }
        .padding(8)
        .clipShape(RoundedRectangle(cornerRadius: 6))
    }
}
