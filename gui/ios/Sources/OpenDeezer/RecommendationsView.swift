import SwiftUI

@MainActor
struct RecommendationsView: View {
    @Environment(\.dismiss) private var dismiss
    @EnvironmentObject private var session: SessionStore
    @StateObject private var model: RecommendationReview

    init(session: SessionStore) {
        let owner = Engine.libraryListener
        let generation = session.profileGeneration
        _model = StateObject(wrappedValue: RecommendationReview(owner: owner) { [weak session] in
            session?.phase == .ready && session?.profileGeneration == generation && Engine.libraryListener == owner
        })
    }

    var body: some View {
        VStack(spacing: 0) {
            if let page = model.page, let index = model.selection,
               let action = page.action(at: index, in: model.tab) {
                confirmation(page, index, action)
            } else {
                List {
                    Section {
                        Picker("Tune my recommendations", selection: Binding(
                            get: { model.tab }, set: { model.open($0) })) {
                            ForEach(RecommendationReview.Tab.allCases, id: \.self) { tab in
                                Text(tab.title).tag(tab)
                            }
                        }
                        .pickerStyle(.menu)
                        .labelsHidden()
                        .disabled(model.working)
                    } footer: {
                        if !model.notice.isEmpty { Text(verbatim: model.notice) }
                    }
                    if model.working {
                        ProgressView().frame(maxWidth: .infinity)
                    } else if let page = model.page {
                        results(page).id(page.handle)
                    } else {
                        Button("Reload") { model.open(model.tab) }
                    }
                }
                .toolbar {
                    if model.page != nil {
                        Button { model.open(model.tab) } label: { Label("Reload", systemImage: "arrow.clockwise") }
                    }
                }
            }
        }
        .navigationTitle("Tune my recommendations")
        .navigationBarTitleDisplayMode(.inline)
        .onAppear { model.open(.includedArtists) }
        .onDisappear { model.close() }
        .onChange(of: session.profileGeneration) { _, _ in model.close() }
        .onChange(of: session.phase) { _, phase in if phase != .ready { model.close() } }
        .onChange(of: model.closed) { _, closed in if closed { dismiss() } }
    }

    private func results(_ page: RecommendationReview.Page) -> some View {
        Section {
            if page.rows.isEmpty { Text("None").foregroundStyle(.secondary) }
            ForEach(page.rows.indices, id: \.self) { index in
                let row = page.rows[index]
                if let action = page.action(at: index, in: model.tab) {
                    Button { model.review(page.handle, at: index) } label: {
                        VStack(alignment: .leading, spacing: 6) {
                            label(row)
                            Text(action == "ban" ? String(localized: "Block from recommendations…")
                                                 : String(localized: "Allow in recommendations…"))
                                .font(.subheadline)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .contentShape(Rectangle())
                    }
                } else {
                    label(row)
                }
            }
            if page.more {
                Button("Next") { model.next(page.handle) }
            }
        } header: {
            if let count = page.estimate { Text(verbatim: "≈\(count)") }
        }
    }

    private func label(_ row: RecommendationReview.Row) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            // In a button `.primary` would be the accent color.
            Text(verbatim: row.name).font(.headline).foregroundStyle(Color.primary)
            if !row.detail.isEmpty {
                Text(verbatim: row.detail).font(.subheadline).foregroundStyle(Color.secondary)
            }
        }
        .fixedSize(horizontal: false, vertical: true)
    }

    private func confirmation(_ page: RecommendationReview.Page, _ index: Int, _ action: String) -> some View {
        let track = model.tab == .excludedTracks
        let question = action == "ban" ? String(localized: "Block this artist from recommendations?")
            : (track ? String(localized: "Allow this track in recommendations again?")
                     : String(localized: "Allow this artist in recommendations again?"))
        let approve = action == "ban" ? String(localized: "Block artist")
            : (track ? String(localized: "Allow track") : String(localized: "Allow artist"))
        return List {
            Section {
                label(page.rows[index])
                Text(verbatim: page.rows[index].id).font(.caption.monospacedDigit()).textSelection(.enabled)
            } header: {
                Text(verbatim: model.tab.title + " · " + String(format: String(localized: "Row %d"), Int32(index + 1)))
            }
            Section {
                Button(approve, role: action == "ban" ? .destructive : nil) { model.confirm(page.handle, at: index) }
                Button("Cancel", role: .cancel) { model.cancel() }
            } header: {
                Text(verbatim: question).textCase(nil).font(.headline).foregroundStyle(.primary)
            }
        }
    }
}
