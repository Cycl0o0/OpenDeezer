import Combine
import SwiftUI

/// The search page: its text, its results and the searches made before.
@MainActor
final class SearchModel: ObservableObject {
    @Published var query = "" { didSet { if query != oldValue { search(after: .milliseconds(300)) } } }
    @Published private(set) var results: SearchResponse?
    @Published private(set) var isSearching = false
    @Published private(set) var errorText: String?
    @Published private(set) var linkFailed = false
    /// The types whose last page of further results did not come.
    @Published private(set) var failedTypes: Set<String> = []
    @Published private(set) var recent: [String] = []

    /// What `results` are for.
    private(set) var searched = ""
    /// The search that waits for its answer.
    private var asked = ""
    private var task: Task<Void, Never>?
    private var loadingTypes: Set<String> = []

    private var text: String { query.trimmingCharacters(in: .whitespacesAndNewlines) }
    var isEmpty: Bool { text.isEmpty }
    /// One Deezer link: typing it searches nothing, Return opens it.
    var isLink: Bool { Engine.looksLikeLink(text) }

    private var sections: AnyCancellable?

    init() {
        // On an iPad the page does not disappear at once while its field is in use.
        sections = Navigation.shared.$section.filter { $0 != .search }.sink { [weak self] _ in self?.leave() }
    }

    /// Searches at once, and keeps the search.
    func submit() {
        guard !isEmpty else { return }
        if isLink { return openLink() }
        search(after: .zero)
        keep(text)
    }

    func submit(_ recent: String) {
        query = recent
        submit()
    }

    func retry() { search(after: .zero) }

    /// Searches once the keys have rested, so that a word is not one search per letter.
    private func search(after pause: Duration) {
        let text = text
        if !text.isEmpty, text == asked { return }
        task?.cancel() // with it goes an answer to older text
        asked = ""
        errorText = nil
        linkFailed = false
        isSearching = !text.isEmpty && text != searched && !isLink
        if text.isEmpty { show(nil, for: "") }
        guard isSearching else { return }
        task = Task {
            try? await Task.sleep(for: pause)
            guard !Task.isCancelled else { return }
            asked = text
            var found: SearchResponse?, failure: String?
            do { found = try await Engine.search(text) } catch { failure = error.localizedDescription }
            guard !Task.isCancelled else { return }
            asked = ""
            show(found, for: found == nil ? "" : text)
            errorText = failure
            isSearching = false
        }
    }

    private func openLink() {
        task?.cancel()
        linkFailed = false
        isSearching = true
        task = Task {
            let opened = await DeezerLinks.open(text)
            guard !Task.isCancelled else { return }
            isSearching = false
            linkFailed = !opened
        }
    }

    /// The page is left: a link that is still opening would open over the next one.
    func leave() {
        guard isSearching, isLink else { return }
        task?.cancel()
        isSearching = false
    }

    private func show(_ found: SearchResponse?, for text: String) {
        results = found
        searched = text
        failedTypes = []
        loadingTypes = []
    }

    /// Gets the next page of one type.
    func more(_ type: String) {
        guard let index = results?.next?[type], loadingTypes.insert(type).inserted else { return }
        failedTypes.remove(type)
        let text = searched
        Task {
            let page = try? await Engine.searchMore(text, type: type, from: index)
            guard text == searched else { return }
            loadingTypes.remove(type)
            if let page { results?.add(page, of: type) } else { failedTypes.insert(type) }
        }
    }

    // MARK: recent searches

    /// A result was opened: this search is worth finding again.
    func keep() { if !searched.isEmpty { keep(searched) } }
    private func keep(_ text: String) { updateRecent { await Engine.addRecentSearch($0, text) } }
    func clearRecent() { updateRecent { await Engine.clearRecentSearches($0) } }
    func loadRecent() { updateRecent { _ in } }

    private func updateRecent(_ change: @escaping (_ listener: String) async -> Void) {
        guard let listener = SessionStore.shared.listenerOnScreen else { return }
        Task {
            await change(listener)
            recent = await Engine.recentSearches(listener)
        }
    }
}

struct SearchView: View {
    @EnvironmentObject private var library: LibraryStore
    @ObservedObject private var navigation = Navigation.shared
    @StateObject private var model = SearchModel()
    @State private var segment: Segment = .tracks

    /// The types, by their names in the engine.
    private enum Segment: String, CaseIterable, Identifiable {
        case tracks = "track", artists = "artist", albums = "album", playlists = "playlist", podcasts = "podcast"
        var id: String { rawValue }
        var titleKey: LocalizedStringKey {
            switch self {
            case .tracks: return "Songs"
            case .artists: return "Artists"
            case .albums: return "Albums"
            case .playlists: return "Playlists"
            case .podcasts: return "Podcasts"
            }
        }
    }

    var body: some View {
        VStack(spacing: 0) {
            if model.linkFailed {
                Text("That link could not be opened")
                    .font(.footnote)
                    .foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.horizontal, 16)
                    .padding(.vertical, 6)
            }
            if model.results != nil { types }
            content
        }
        .navigationTitle("Search")
        .opensPages()
        .searchable(text: $model.query, isPresented: $navigation.isSearching, placement: .navigationBarDrawer(displayMode: .always), prompt: "Songs, artists, albums")
        .onSubmit(of: .search) { model.submit() }
        .modifier(SearchFocus(request: navigation.searchRequest))
        .onAppear { model.loadRecent() }
        .onDisappear { model.leave() }
        .onChange(of: model.linkFailed) { _, failed in
            if failed { UIAccessibility.post(notification: .announcement, argument: String(localized: "That link could not be opened")) }
        }
        .task { if library.shelves == nil { await library.refreshPlaylists() } } // for the hearts
        .libraryEditAlert()
    }

    /// Five names do not fit a segmented control on an iPhone.
    private var types: some View {
        ScrollViewReader { proxy in
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 8) {
                    ForEach(Segment.allCases) { type in
                        let isSelected = type == segment
                        Button { segment = type } label: {
                            Text(type.titleKey)
                                .font(.subheadline.weight(.medium))
                                .foregroundStyle(isSelected ? .white : .primary)
                                .padding(.horizontal, 14)
                                .frame(minHeight: 34)
                                .background(isSelected ? Palette.fill : Color(.secondarySystemFill), in: Capsule())
                                .frame(minHeight: 44)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityAddTraits(isSelected ? .isSelected : [])
                    }
                }
                .padding(.horizontal, 16)
            }
            .onChange(of: segment) { withAnimation { proxy.scrollTo(segment.id, anchor: .center) } }
        }
    }

    @ViewBuilder private var content: some View {
        if model.isEmpty || (model.isLink && model.results == nil) {
            Group {
                if model.recent.isEmpty {
                    ContentUnavailableMessage(systemImage: "magnifyingglass", title: "Search Deezer", message: String(localized: "Find songs, artists, albums and playlists."))
                } else {
                    recentSearches
                }
            }
            .searchProgress(model.isSearching)
        } else if let error = model.errorText {
            ContentUnavailableMessage(
                systemImage: "wifi.slash", title: "Search failed", message: error,
                retry: { model.retry() }
            )
        } else if let results = model.results {
            if resultCount(in: results) == 0 {
                ContentUnavailableMessage(
                    systemImage: "magnifyingglass", title: "Nothing found",
                    message: String(localized: "Try a different search.")
                )
                .searchProgress(model.isSearching)
            } else {
                // The results stay until the next ones are there.
                list(results)
                    .searchProgress(model.isSearching)
            }
        } else {
            ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }

    private var recentSearches: some View {
        List {
            Section {
                ForEach(model.recent, id: \.self) { text in
                    Button {
                        model.submit(text)
                    } label: {
                        Label {
                            Text(text).foregroundStyle(.primary).lineLimit(1)
                        } icon: {
                            Image(systemName: "clock").foregroundStyle(.secondary)
                        }
                        .frame(maxWidth: .infinity, minHeight: 28, alignment: .leading)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                }
            } header: {
                HStack {
                    Text("Recent Searches")
                    Spacer()
                    Button("Clear") { model.clearRecent() }
                        .font(.subheadline)
                        .frame(minHeight: 44)
                        .accessibilityHint("Recent Searches")
                }
            }
        }
        .listStyle(.plain)
        .scrollDismissesKeyboard(.interactively)
    }

    private func list(_ results: SearchResponse) -> some View {
        List {
            switch segment {
            case .tracks:
                ForEach(results.tracks) { track in
                    TrackRow(track: track, tracks: results.tracks, onPlay: { model.keep() })
                }
            case .artists:
                ForEach(results.artists ?? []) { artist in
                    NavigationLink {
                        ArtistView(artistID: artist.id, artistName: artist.name).onAppear { model.keep() }
                    } label: {
                        HStack {
                            RemoteArtwork(url: artist.artworkUrl, cornerRadius: 22)
                                .frame(width: 44, height: 44)
                                .clipShape(Circle())
                            Text(artist.name)
                        }
                    }
                    .libraryAction(.artist, id: artist.id)
                }
            case .albums:
                ForEach(results.albums) { album in
                    NavigationLink { AlbumDetailView(album: album).onAppear { model.keep() } } label: {
                        row(album.artworkUrl, album.name, Text(album.artistLine))
                    }
                    .libraryAction(.album, id: album.id)
                }
            case .playlists:
                ForEach(results.playlists) { playlist in
                    NavigationLink { PlaylistDetailView(playlist: playlist).onAppear { model.keep() } } label: {
                        row(playlist.artworkUrl, playlist.name, Text("\(playlist.trackCount) songs"))
                    }
                    .libraryAction(.playlist, id: playlist.id)
                }
            case .podcasts:
                ForEach(results.podcasts ?? []) { podcast in
                    NavigationLink { PodcastDetailView(podcast: podcast).onAppear { model.keep() } } label: {
                        row(podcast.artworkUrl, podcast.name, Text("\(podcast.episodeCount) episodes"))
                    }
                }
            }
            if let next = results.next?[segment.rawValue] {
                Group {
                    if model.failedTypes.contains(segment.rawValue) {
                        Button("Retry") { model.more(segment.rawValue) }
                    } else {
                        // Again for each page: the end can still be in view after a short one.
                        ProgressView().task(id: next) { model.more(segment.rawValue) }
                    }
                }
                .frame(maxWidth: .infinity, minHeight: 44)
                .listRowSeparator(.hidden)
                .id("\(segment.rawValue)-\(next)")
            }
        }
        // A list of its own for each type, as an artist and an album can have the same
        // id, and for each search, which begins at its top.
        .id("\(segment.rawValue)-\(model.searched)")
        .listStyle(.plain)
        .scrollDismissesKeyboard(.interactively)
    }

    private func row(_ artwork: String, _ title: String, _ caption: Text) -> some View {
        HStack {
            RemoteArtwork(url: artwork, cornerRadius: 6)
                .frame(width: 44, height: 44)
            VStack(alignment: .leading) {
                Text(title)
                caption.font(.caption).foregroundStyle(.secondary)
            }
        }
    }

    private func resultCount(in results: SearchResponse) -> Int {
        switch segment {
        case .tracks: return results.tracks.count
        case .artists: return results.artists?.count ?? 0
        case .albums: return results.albums.count
        case .playlists: return results.playlists.count
        case .podcasts: return results.podcasts?.count ?? 0
        }
    }
}

extension View {
    /// A small spinner over older results, while the next search runs.
    func searchProgress(_ isSearching: Bool) -> some View {
        overlay(alignment: .top) {
            if isSearching {
                ProgressView()
                    .padding(10)
                    .background(.regularMaterial, in: Circle())
                    .padding(.top, 8)
            }
        }
    }
}

/// ⌘F puts the cursor back in a field that is still open from before; opening it does so the first time.
private struct SearchFocus: ViewModifier {
    let request: Int
    @FocusState private var isFocused: Bool

    func body(content: Content) -> some View {
        if #available(iOS 18.0, *) {
            content
                .searchFocused($isFocused)
                .onChange(of: request) { isFocused = true }
        } else {
            content
        }
    }
}
