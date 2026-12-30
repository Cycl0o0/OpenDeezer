import SwiftUI

struct RecommendationSheet: View {
    @EnvironmentObject private var app: AppState
    @Environment(\.dismiss) private var dismiss
    @ObservedObject var model: RecommendationReview

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text(L("Tune my recommendations")).font(.title2.bold())
            if let page = model.page, let index = model.selection, let action = page.action(at: index) {
                confirmation(page, index, action)
            } else {
                Picker(L("Tune my recommendations"), selection: Binding(
                    get: { model.tab }, set: { model.open($0) })) {
                    ForEach(RecommendationReview.Tab.allCases, id: \.self) { tab in
                        Text(tab.title).tag(tab)
                    }
                }
                .labelsHidden()
                .pickerStyle(.segmented)
                .disabled(model.working)
                if !model.notice.isEmpty {
                    Text(verbatim: model.notice).foregroundStyle(.secondary)
                }
                if let page = model.page {
                    rows(page).id(page.handle)
                } else {
                    Spacer()
                    if model.working { ProgressView().frame(maxWidth: .infinity) }
                    Spacer()
                }
                HStack {
                    Button(L("Refresh")) { model.open(model.tab) }.disabled(model.working)
                    if let count = model.page?.estimate {
                        Text(verbatim: "≈\(count)").foregroundStyle(.secondary)
                    }
                    Spacer()
                    if let page = model.page, page.more {
                        Button(L("Next")) { model.next(page.handle) }
                    }
                    Button(L("Done")) { dismiss() }.keyboardShortcut(.cancelAction)
                }
            }
        }
        .padding(22)
        .frame(minWidth: 570, idealWidth: 640, minHeight: 420, idealHeight: 500)
        .onAppear { model.open(.includedArtists) }
        .onDisappear { model.close() }
        .onChange(of: app.listenerGen) { _, _ in model.close(); dismiss() }
        .onChange(of: model.closed) { _, closed in if closed { dismiss() } }
    }

    private func rows(_ page: RecommendationReview.Page) -> some View {
        List {
            if page.rows.isEmpty { Text(L("None")).foregroundStyle(.secondary) }
            ForEach(page.rows.indices, id: \.self) { index in
                let row = page.rows[index]
                HStack(spacing: 12) {
                    label(row)
                    Spacer()
                    if let action = page.action(at: index) {
                        Button(action == "ban" ? L("Block from recommendations…") : L("Allow in recommendations…")) {
                            model.review(page.handle, at: index)
                        }
                        .buttonStyle(.bordered)
                    }
                }
                .padding(.vertical, 4)
            }
        }
    }

    private func label(_ row: RecommendationReview.Row) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            Text(verbatim: row.name).font(.headline)
            if !row.detail.isEmpty {
                Text(verbatim: row.detail).font(.callout).foregroundStyle(.secondary)
            }
        }
        .fixedSize(horizontal: false, vertical: true)
        .textSelection(.enabled)
    }

    private func confirmation(_ page: RecommendationReview.Page, _ index: Int, _ action: String) -> some View {
        let track = model.tab == .excludedTracks
        let question = action == "ban" ? L("Block this artist from recommendations?")
            : (track ? L("Allow this track in recommendations again?") : L("Allow this artist in recommendations again?"))
        return VStack(alignment: .leading, spacing: 14) {
            Text(question).font(.headline)
            ScrollView {
                VStack(alignment: .leading, spacing: 10) {
                    Text(verbatim: model.tab.title + " · " + Lf("Row %d", index + 1)).foregroundStyle(.secondary)
                    label(page.rows[index])
                    Text(verbatim: "ID: " + page.rows[index].id).font(.caption.monospacedDigit())
                        .textSelection(.enabled)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            HStack {
                Spacer()
                Button(L("Cancel")) { model.cancel() }.keyboardShortcut(.cancelAction)
                Button(action == "ban" ? L("Block artist") : (track ? L("Allow track") : L("Allow artist"))) {
                    model.confirm(page.handle, at: index)
                }
            }
        }
    }
}
