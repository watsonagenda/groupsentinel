import SwiftUI
import QunshaoEngine
import QunshaoDesign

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
            if let response {
                if let message = failure.inlineMessage {
                    RefreshErrorBanner(message: message) { Task { await load() } }
                    Divider()
                }
                if response.cards.isEmpty {
                    emptyState
                } else {
                    List {
                        ForEach(response.cards) { card in
                            PendingCardRow(card: card) { lane in
                                Task {
                                    do {
                                        _ = try await model.postReview(seq: card.seq, lane: lane)
                                        errorText = nil
                                        await load()
                                    } catch { errorText = error.localizedDescription }
                                }
                            }
                            .listRowBackground(Color.clear)
                        }
                    }
                    .listStyle(.inset)
                    .animation(Motion.snappy, value: response.cards.map(\.id))
                }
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
        .navigationTitle("待定")
        .toolbar {
            ToolbarItem(placement: .primaryAction) {
                Button {
                    Task { await load() }
                } label: {
                    Image(systemName: "arrow.clockwise")
                }
                .help("刷新待定")
                .accessibilityLabel("刷新待定")
                .disabled(loading)
            }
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
        UnavailableState(
            systemImage: "wifi.exclamationmark",
            title: "待定页没能取到数据",
            message: message,
            actionTitle: "重试",
            action: { Task { await load() } }
        )
    }

    private var emptyState: some View {
        UnavailableState(
            systemImage: "tray.full",
            title: "没有待定消息",
            message: "模型拿不准的消息会出现在这里。",
            actionTitle: "刷新",
            action: { Task { await load() } }
        )
    }
}

private struct PendingCardRow: View {
    let card: Card
    let onReview: (Lane) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: Spacing.s) {
            HStack(spacing: Spacing.s) {
                Text("#\(card.seq)")
                    .font(TypographyRole.caption.font.weight(.semibold))
                    .foregroundStyle(DesignColor.textSecondary)
                if card.uncertain {
                    Text("模型拿不准")
                        .font(TypographyRole.caption.font)
                        .foregroundStyle(NoticeLevel.warning.color)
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
            Text(card.text)
                .font(TypographyRole.body.font)
                .foregroundStyle(DesignColor.text)
                .textSelection(.enabled)
            if let reason = card.reason, !reason.isEmpty {
                Text("理由：\(reason)")
                    .font(TypographyRole.caption.font)
                    .foregroundStyle(DesignColor.textSecondary)
                    .textSelection(.enabled)
            }
        }
        .padding(Spacing.m)
        .background(
            RoundedRectangle(cornerRadius: Radius.card)
                .fill(DesignColor.surface)
        )
        .clipShape(RoundedRectangle(cornerRadius: Radius.card))
    }
}
