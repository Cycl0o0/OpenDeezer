import SwiftUI

@MainActor
struct FlowView: View {
    @EnvironmentObject private var player: PlayerController
    @EnvironmentObject private var session: SessionStore
    @State private var tuning = false
    @StateObject private var browser = FlowBrowser()
    @State private var review: FlowChoice?
    @State private var change: FlowChange?
    /// A page opened from here is over the mix, which waits for the way back.
    @State private var isCovered = false

    var body: some View {
        Group {
            if browser.opening {
                ProgressView()
            } else if let page = shown {
                let rows = page.version == nil ? browser.tracks : player.queue
                List {
                    Section {
                        Button {
                            browser.play(page, index: 0, player: player)
                        } label: {
                            // Not a Label: a list tints its icon, purple on purple.
                            HStack {
                                Image(systemName: "play.fill").accessibilityHidden(true)
                                Text("Play Flow")
                            }
                            .frame(maxWidth: .infinity)
                        }
                        .glassButton(prominent: true)
                        .tint(Palette.fill)
                        .listRowSeparator(.hidden)
                    }
                    ForEach(Array(rows.enumerated()), id: \.offset) { index, track in
                        TrackRow(track: track, tracks: rows, playSelection: {
                            browser.play(page, index: index, player: player)
                        }, recommendation: { block in
                            guard !browser.working, browser.owns(page) else { return }
                            change = FlowChange(page: page, track: track, block: block)
                        })
                    }
                }
                .listStyle(.plain)
                .safeAreaInset(edge: .bottom) {
                    if let notice = browser.notice {
                        Text(notice)
                            .font(.callout)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .padding()
                            .background(.background)
                    }
                }
                .disabled(browser.working)
                .overlay { if browser.working { ProgressView() } }
                .toolbar {
                    ToolbarItem(placement: .topBarTrailing) {
                        choices(page)
                    }
                }
            } else if browser.failed || browser.page != nil {
                ContentUnavailableMessage(
                    systemImage: "waveform", title: "Flow unavailable",
                    message: String(localized: "Try again later."),
                    retry: { Task { await browser.open(player: player) } }
                )
            } else {
                ContentUnavailableMessage(systemImage: "waveform", title: "Flow is empty", message: String(localized: "Try again later."))
            }
        }
        .navigationTitle(browser.title)
        .opensPages(isCovered: $isCovered)
        .task { if shown == nil { await browser.open(player: player) } }
        .refreshable { await browser.open(player: player) }
        .onDisappear {
            // On an iPad the player covers the page too.
            guard !isCovered, !Navigation.shared.showNowPlaying else { return }
            review = nil
            change = nil
            browser.dismiss(player: player)
        }
        .sheet(isPresented: $tuning) {
            NavigationStack {
                RecommendationsView(session: session)
                    .toolbar {
                        ToolbarItem(placement: .cancellationAction) {
                            Button("Done") { tuning = false }
                        }
                    }
            }
        }
        .sheet(item: $review, onDismiss: browser.clearReview) { choice in
            if let page = browser.page {
                FlowSettingsSheet(browser: browser, page: page, choice: choice)
            }
        }
        .alert(change?.block == true ? String(localized: "Block this track from recommendations?") : String(localized: "Allow this track in recommendations again?"),
               isPresented: Binding(get: { change != nil }, set: { if !$0 { change = nil } }),
               presenting: change) { item in
            Button(item.block ? String(localized: "Block track") : String(localized: "Allow track"), role: item.block ? .destructive : nil) {
                change = nil
                browser.submit(item)
            }
            Button("Cancel", role: .cancel) {}
        } message: { item in
            Text(item.track.name + "\n" + item.track.artistLine)
        }
    }

    /// The preview, or the mix that plays until another queue takes its place.
    private var shown: FlowPage? {
        guard let page = browser.page, page.current,
              page.version == nil || player.playingMix?.id == page.id else { return nil }
        return page
    }

    private func choices(_ page: FlowPage) -> some View {
        Menu {
            ForEach(page.choices) { choice in
                Button(choice.title) { Task { await browser.open(player: player, choice: choice) } }
            }
            if !page.choices.isEmpty {
                Menu("Flow settings…") {
                    ForEach(page.choices) { choice in
                        Button(choice.title) { review = choice }
                    }
                }
            }
            Button("Tune my recommendations") { tuning = true }
            Button("New Flow") { Task { await browser.open(player: player) } }
        } label: {
            Label("Flow mixes", systemImage: "slider.horizontal.3")
        }
        .disabled(browser.working)
    }
}

@MainActor
private struct FlowSettingsSheet: View {
    @ObservedObject var browser: FlowBrowser
    let page: FlowPage
    let choice: FlowChoice
    @Environment(\.dismiss) private var dismiss
    @State private var confirmReset = false

    var body: some View {
        NavigationStack {
            List {
                if browser.working { ProgressView() }
                if let notice = browser.notice { Text(notice).foregroundStyle(.secondary) }
                if let settings = browser.settings {
                    if settings.Customizable {
                        groups("Used by Flow", settings.Considered ?? [])
                        groups("Outside this mix", settings.Excluded ?? [])
                        if settings.canReset {
                            Button("Reset groups…", role: .destructive) { confirmReset = true }
                        }
                    } else {
                        Text("This mix has no adjustable groups.")
                    }
                } else if !browser.working {
                    Button("Retry") { browser.read(choice, in: page) }
                }
            }
            .navigationTitle(choice.title)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("Done") { dismiss() }.disabled(browser.working)
                }
            }
            .interactiveDismissDisabled(browser.working)
            .task { browser.read(choice, in: page) }
            .alert("Reset all group changes for this mix?", isPresented: $confirmReset) {
                Button("Reset groups", role: .destructive) { browser.read(choice, in: page, reset: true) }
                Button("Cancel", role: .cancel) {}
            } message: { Text(choice.title) }
        }
    }

    private func groups(_ title: LocalizedStringKey, _ items: [FlowSettings.Group]) -> some View {
        Section(title) {
            if items.isEmpty { Text("None").foregroundStyle(.secondary) }
            ForEach(items, id: \.ID) { group in
                VStack(alignment: .leading, spacing: 4) {
                    Text(group.Title)
                    if !group.Enabled { Text("Off").font(.caption).foregroundStyle(.secondary) }
                    if group.Edited {
                        Text("Edited").font(.caption).foregroundStyle(.secondary)
                    }
                }
            }
        }
    }
}
