import SwiftUI

// What the search page does beyond its first results: searching while typing, the
// searches this listener made before, and a page with everything of one type.
// The types are the engine's: "track", "album", "artist", "playlist", "podcast".

extension AppState {
    private var typed: String { query.trimmingCharacters(in: .whitespaces) }

    /// Searches once the keys have rested, so that a word is not one search per letter.
    func searchWhileTyping() {
        searchPause?.cancel()
        let q = typed
        guard !q.isEmpty else { return clearSearch() }
        guard !Core.looksLikeLink(q) else { // Return opens it
            if q != searchAsked { // unless Return came first
                searchAsked = searched
                searching = false
            }
            return
        }
        searchPause = Task {
            try? await Task.sleep(for: .milliseconds(300))
            if !Task.isCancelled { search(q) }
        }
    }

    /// Return: searches at once, and keeps the search.
    func runSearch() {
        searchPause?.cancel()
        guard !typed.isEmpty else { return }
        if Core.looksLikeLink(typed) { return openLink(typed) }
        keepSearch(typed)
        search(typed)
    }

    private func search(_ q: String) {
        guard q != searchAsked || searchFailed else { return }
        searchAsked = q
        searchFailed = false
        searching = true
        forListener({ Core.search(q) }) { r in
            guard self.searchAsked == q else { return } // the text has changed since
            self.showResults(r)
            self.searchFailed = r == nil
            self.searched = q
            self.searching = false
        }
    }

    /// A Deezer link is not a search: what it points to opens over the results.
    private func openLink(_ link: String) {
        searchAsked = link
        searching = true
        forListener({
            let found = Core.resolveLink(link)
            return (found, found?.kind == "track" ? Core.track(found?.id ?? "") : nil)
        }) { found, song in
            guard self.searchAsked == link else { return } // the text has changed since
            self.searchAsked = self.searched
            self.searching = false
            guard self.section == .search, self.path.isEmpty else { return } // another page is open
            if let found, self.openResolved(found, song: song) { return }
            self.showNotice(L("That link could not be opened"), "")
        }
    }

    func clearSearch() {
        searchPause?.cancel()
        searchAsked = ""
        searched = ""
        searching = false
        searchFailed = false
        showResults(nil)
    }

    private func showResults(_ r: SearchResponse?) {
        searchTracks = r?.tracks ?? []
        searchAlbums = r?.albums ?? []
        searchArtists = r?.artists ?? []
        searchPlaylists = r?.playlists ?? []
        searchPodcasts = r?.podcasts ?? []
        searchNext = r?.next ?? [:]
    }

    var nothingFound: Bool {
        !searched.isEmpty && !searching && !searchFailed && searchTracks.isEmpty && searchAlbums.isEmpty
            && searchArtists.isEmpty && searchPlaylists.isEmpty && searchPodcasts.isEmpty
    }

    // MARK: recent searches

    /// Return, or a result was opened: this search is worth finding again.
    func keepSearch(_ q: String) { updateRecentSearches { Core.addRecentSearch($0, q) } }
    func clearRecentSearches() { updateRecentSearches { Core.clearRecentSearches($0) } }
    func loadRecentSearches() { updateRecentSearches { _ in } }

    private func updateRecentSearches(_ change: @escaping @Sendable (_ listener: String) -> Void) {
        let listener = listenerKey
        forListener({ () -> [String] in
            change(listener)
            return Core.recentSearches(listener)
        }) { self.recentSearches = $0 }
    }

    // MARK: everything of one type

    func showAll(_ kind: String, title: String) {
        path.append(ResultsPage(kind: kind, title: title, query: searched, first: SearchResponse(
            tracks: searchTracks, albums: searchAlbums, playlists: searchPlaylists,
            artists: searchArtists, podcasts: searchPodcasts, next: searchNext)))
    }
}

/// Opens with the results already there, and gets more as the list is scrolled.
final class ResultsPage: Page {
    let kind: String
    let query: String
    @Published var tracks: [Track] = []
    @Published var albums: [Album] = []
    @Published var artists: [ArtistInfo] = []
    @Published var playlists: [Playlist] = []
    @Published var podcasts: [Podcast] = []
    @Published var next: Int? // nil: that was everything

    init(kind: String, title: String, query: String, first: SearchResponse) {
        self.kind = kind; self.query = query
        super.init(title: title)
        add(first)
        loading = false
    }

    func more() {
        guard let next, !loading else { return }
        loading = true
        failed = false
        let (query, kind) = (query, kind)
        Task.detached {
            let r = Core.searchMore(query, kind: kind, from: next)
            await MainActor.run {
                if let r { self.add(r) } else { self.failed = true }
                self.loading = false
            }
        }
    }

    private func add(_ r: SearchResponse) {
        switch kind {
        case "track": Self.add(r.tracks, to: &tracks)
        case "album": Self.add(r.albums, to: &albums)
        case "artist": Self.add(r.artists ?? [], to: &artists)
        case "playlist": Self.add(r.playlists, to: &playlists)
        default: Self.add(r.podcasts ?? [], to: &podcasts)
        }
        next = r.next?[kind]
    }

    /// Deezer repeats some results from one page to the next.
    private static func add<T: Identifiable>(_ new: [T], to list: inout [T]) {
        var seen = Set(list.map(\.id))
        list += new.filter { seen.insert($0.id).inserted }
    }
}

struct ResultsView: View {
    @EnvironmentObject var app: AppState
    @ObservedObject var page: ResultsPage

    var body: some View {
        ScrollView {
            LazyVStack(spacing: 0) {
                if page.kind == "track" {
                    TrackTable(tracks: page.tracks)
                } else {
                    rows.padding(.horizontal, 24).padding(.vertical, 5)
                }
                if page.failed {
                    SearchFailed { page.more() }.padding(24)
                } else if page.next != nil {
                    ProgressView().controlSize(.small).padding(24)
                        .onAppear { page.more() }
                        .onChange(of: page.next) { page.more() } // it was still in view
                }
            }
            .padding(.top, 8).padding(.bottom, 24)
        }
        .scrollContentBackground(.hidden)
        .navigationSubtitle(page.query)
    }

    @ViewBuilder private var rows: some View {
        ForEach(page.albums) { a in
            CompactRow(url: a.artworkUrl, title: a.name, sub: a.artistLine,
                       linkKind: "album", linkId: a.id) { app.openAlbum(a) }
        }
        ForEach(page.artists) { ar in
            CompactRow(url: ar.artworkUrl, title: ar.name,
                       sub: ar.nbFans > 0 ? Lp("%d fans", ar.nbFans) : L("Artist"),
                       linkKind: "artist", linkId: ar.id) { app.openArtist(ar.id) }
        }
        ForEach(page.playlists) { p in
            CompactRow(url: p.artworkUrl, title: p.name, sub: Lp("%d tracks", p.trackCount),
                       linkKind: "playlist", linkId: p.id) {
                app.openPlaylist(p, owned: p.canEdit == true)
            }
        }
        ForEach(page.podcasts) { PodcastResult(podcast: $0) }
    }
}

struct PodcastResult: View {
    @EnvironmentObject var app: AppState
    let podcast: Podcast
    var search = "" // to keep once it is opened

    var body: some View {
        CompactRow(url: podcast.artworkUrl, title: podcast.name,
                   sub: podcast.episodeCount > 0 ? Lp("%d episodes", podcast.episodeCount) : L("Podcast"),
                   linkKind: "show", linkId: podcast.id) {
            if !search.isEmpty { app.keepSearch(search) }
            app.openPodcast(podcast)
        }
    }
}

struct SearchFailed: View {
    let onRetry: () -> Void

    var body: some View {
        VStack(spacing: 10) {
            Text(L("Couldn't search.")).foregroundStyle(DZ.textSec)
            Button(L("Retry"), action: onRetry)
        }
        .frame(maxWidth: .infinity)
    }
}

/// Under the empty search field.
struct RecentSearches: View {
    @EnvironmentObject var app: AppState

    var body: some View {
        SwiftUI.Section {
            ForEach(app.recentSearches, id: \.self) { q in
                Button { app.query = q; app.runSearch() } label: {
                    Label(q, systemImage: "clock").lineLimit(1)
                        .foregroundStyle(DZ.textPri)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(.vertical, 4)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .listRowBackground(Color.clear)
            }
        } header: {
            SearchHeader(title: L("Recent Searches"), action: L("Clear")) { app.clearRecentSearches() }
        }
    }
}

struct SearchHeader: View {
    let title: String
    var action: String?
    var onAction: () -> Void = {}

    var body: some View {
        HStack {
            Text(title).font(.system(size: 12, weight: .bold)).foregroundStyle(DZ.textSec)
            Spacer()
            if let action {
                Button(action, action: onAction)
                    .buttonStyle(.plain).font(.system(size: 12)).foregroundStyle(DZ.accent)
                    .accessibilityLabel("\(action), \(title)")
            }
        }
    }
}
