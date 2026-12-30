import SwiftUI

/// The show page and the feed share edits. A pop during a save must not
/// publish an older read or send the same change a second time.
@MainActor
final class PodcastLibrary: ObservableObject {
    static let shared = PodcastLibrary()
    @Published private(set) var shelf: PodcastShelf?
    @Published private(set) var saving = false
    @Published private(set) var loading = false
    @Published private(set) var failed = false
    private var request = UUID()
    private var wantsFeed = false

    func clear() {
        request = UUID()
        wantsFeed = false
        shelf = nil
        saving = false
        loading = false
        failed = false
    }

    func refresh(feed: Bool = false) async {
        wantsFeed = feed
        guard !saving, let epoch = SessionStore.shared.listenerEpoch else { return }
        let owner = Engine.libraryListener
        let token = UUID()
        request = token
        loading = true
        let result = await Engine.podcasts(owner, .init(action: feed ? "feed" : "library"))
        guard request == token else { return }
        loading = false
        guard SessionStore.shared.listenerEpoch == epoch, Engine.libraryListener == owner else { return }
        failed = result == nil
        shelf = result
    }

    func change(_ edit: PodcastShelf.Request, from displayed: PodcastShelf) {
        guard !saving, let epoch = SessionStore.shared.listenerEpoch,
              displayed.listener == Engine.libraryListener, shelf === displayed else { return }
        let token = UUID()
        request = token
        saving = true
        loading = false
        Task {
            guard request == token else { return }
            guard SessionStore.shared.listenerEpoch == epoch else { clear(); return }
            let result = await Engine.podcasts(displayed.listener, edit)
            guard request == token else { return }
            saving = false
            guard SessionStore.shared.listenerEpoch == epoch, Engine.libraryListener == displayed.listener else { return }
            failed = result == nil
            shelf = result
            if wantsFeed, result != nil { await refresh(feed: true) }
        }
    }
}

struct PodcastsView: View {
    @EnvironmentObject private var session: SessionStore

    var body: some View {
        PodcastBrowser()
            .id(session.listenerEpoch)
            .disabled(session.listenerEpoch == nil)
            .opensPages()
    }
}

private struct PodcastBrowser: View {
    @ObservedObject private var library = PodcastLibrary.shared
    @EnvironmentObject private var player: PlayerController
    @State private var query = ""
    @State private var latest = false
    @State private var results: [Podcast]?
    @State private var searchError: String?
    @State private var isSearching = false
    @State private var searchTask: Task<Void, Never>?

    private var term: String { query.trimmingCharacters(in: .whitespacesAndNewlines) }

    var body: some View {
        List {
            if term.isEmpty {
                Picker("Podcasts", selection: $latest) {
                    Text("My podcasts").tag(false)
                    Text("Latest episodes").tag(true)
                }
                .pickerStyle(.segmented)
                .listRowSeparator(.hidden)

                PodcastStatus(feed: latest)
                if let shelf = library.shelf, !library.failed {
                    if shelf.shows.isEmpty {
                        ContentUnavailableMessage(systemImage: "mic.fill", title: "Search Podcasts",
                            message: String(localized: "Find shows by name to browse their episodes."))
                    } else if latest {
                        if shelf.missing > 0 {
                            Label("Some shows couldn’t load. Refresh to try again.", systemImage: "exclamationmark.triangle")
                                .font(.subheadline).foregroundStyle(.secondary)
                        }
                        if let rows = shelf.latest, !rows.isEmpty {
                            EpisodeRows(episodes: rows, feed: true)
                        } else if !library.loading && !library.saving && shelf.missing == 0 {
                            Text("No episodes yet").foregroundStyle(.secondary)
                        }
                    } else {
                        shows(shelf.shows.map(\.podcast))
                    }
                }
            } else if let searchError {
                ContentUnavailableMessage(systemImage: "mic.slash", title: "Search failed",
                                          message: searchError, retry: { startSearch(after: .zero) })
            } else if let results {
                if results.isEmpty {
                    ContentUnavailableMessage(systemImage: "mic.slash", title: "No podcasts found",
                                              message: String(localized: "Try a different search."))
                } else {
                    shows(results)
                }
            } else {
                ProgressView().frame(maxWidth: .infinity)
            }
        }
        .listStyle(.plain)
        .scrollDismissesKeyboard(.interactively)
        // The results stay until the next ones are there.
        .searchProgress(isSearching && results != nil)
        .navigationTitle("Podcasts")
        // Always a field, as on the search page: an iPad would show a button in its place.
        .searchable(text: $query, placement: .navigationBarDrawer(displayMode: .always), prompt: "Search podcasts")
        .onSubmit(of: .search) { if isSearching || searchError != nil { startSearch(after: .zero) } }
        // Searches once the keys have rested.
        .onChange(of: query) { startSearch(after: .milliseconds(300)) }
        .task(id: latest) { await library.refresh(feed: latest) }
        .refreshable {
            if term.isEmpty {
                await library.refresh(feed: latest)
            } else {
                startSearch(after: .zero)
                await searchTask?.value
            }
        }
        .onChange(of: player.state) { _, state in
            if term.isEmpty && (state == .stopped || state == .errored) {
                Task { await library.refresh(feed: latest) }
            }
        }
    }

    private func startSearch(after pause: Duration) {
        searchTask?.cancel()
        searchTask = nil
        searchError = nil
        let term = term
        isSearching = !term.isEmpty
        guard isSearching else {
            results = nil
            return
        }
        searchTask = Task {
            try? await Task.sleep(for: pause)
            if !Task.isCancelled { await search(term) }
        }
    }

    private func search(_ term: String) async {
        let owner = Engine.libraryListener
        var found: [Podcast]?, failure: String?
        do { found = try await Engine.searchPodcasts(term) } catch { failure = error.localizedDescription }
        guard !Task.isCancelled, term == self.term, owner == Engine.libraryListener else { return }
        results = found
        searchError = failure
        isSearching = false
    }

    private func shows(_ items: [Podcast]) -> some View {
        ForEach(items) { podcast in
            NavigationLink { PodcastDetailView(podcast: podcast) } label: {
                HStack {
                    RemoteArtwork(url: podcast.artworkUrl, cornerRadius: 8)
                        .frame(width: 52, height: 52)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(podcast.name).font(.body)
                        if podcast.episodeCount > 0 {
                            Text("\(podcast.episodeCount) episodes").font(.caption).foregroundStyle(.secondary)
                        }
                    }
                }
            }
        }
    }
}

private struct PodcastStatus: View {
    @ObservedObject private var library = PodcastLibrary.shared
    let feed: Bool

    var body: some View {
        if library.failed && !library.loading {
            ContentUnavailableMessage(systemImage: "mic.slash", title: "Couldn’t update podcasts",
                                      message: String(localized: "Try again later."),
                                      retry: { Task { await library.refresh(feed: feed) } })
        } else if library.loading || library.saving {
            ProgressView().frame(maxWidth: .infinity)
        }
    }
}

struct PodcastDetailView: View {
    @State var podcast: Podcast
    @ObservedObject private var library = PodcastLibrary.shared
    @EnvironmentObject private var session: SessionStore
    @EnvironmentObject private var player: PlayerController
    @State private var episodeRequest = UUID()
    @State private var episodes: [Episode] = []
    @State private var isLoading = true
    @State private var errorText: String?
    @State private var linkCopied = false

    /// What the shelf keeps. A podcast opened by its link has its name once the episodes are there.
    private var show: PodcastShelf.Show? {
        guard !podcast.name.isEmpty else { return nil }
        return .init(id: podcast.id, name: podcast.name, artworkUrl: podcast.artworkUrl)
    }

    var body: some View {
        List {
            Section {
                VStack(spacing: 10) {
                    RemoteArtwork(url: podcast.artworkUrl, cornerRadius: 12)
                        .frame(width: 160, height: 160)
                    Text(show?.name ?? String(localized: "Podcasts")).font(.title3.bold()).multilineTextAlignment(.center)
                    if !podcast.description.isEmpty {
                        Text(podcast.description)
                            .font(.footnote)
                            .foregroundStyle(.secondary)
                            .multilineTextAlignment(.center)
                            .lineLimit(4)
                    }
                    if let shelf = library.shelf, let show {
                        let following = shelf.follows(show.id)
                        Button(following ? "Unfollow" : "Follow") {
                            library.change(.init(action: following ? "unfollow" : "follow", show: show),
                                           from: shelf)
                        }
                        .buttonStyle(.bordered)
                        .disabled(library.saving)
                    }
                }
                .frame(maxWidth: .infinity)
                .padding(.vertical, 12)
            }
            .listRowInsets(EdgeInsets())
            .listRowBackground(Color.clear)
            .listRowSeparator(.hidden)

            PodcastStatus(feed: false)
            if isLoading {
                ProgressView().frame(maxWidth: .infinity)
            } else if let error = errorText {
                ContentUnavailableMessage(
                    systemImage: "mic.slash", title: "Couldn't load episodes", message: error,
                    retry: { Task { await load() } }
                )
            } else if episodes.isEmpty {
                ContentUnavailableMessage(
                    systemImage: "mic.slash", title: "No episodes found",
                    message: String(localized: "Try again later.")
                )
            } else {
                EpisodeRows(episodes: episodes)
            }
        }
        .listStyle(.plain)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Menu {
                    DeezerLinks.menuItems(kind: "show", id: podcast.id, copied: $linkCopied)
                } label: {
                    Image(systemName: "ellipsis.circle")
                }
                .accessibilityLabel("More")
            }
        }
        .linkCopiedAlert($linkCopied)
        .onChange(of: session.listenerEpoch) {
            episodes = []
            errorText = nil
            isLoading = true
        }
        .task(id: session.listenerEpoch) { await load() }
        .refreshable { await load() }
        .opensPages()
        .onChange(of: player.state) { _, state in
            if state == .stopped || state == .errored {
                Task { await library.refresh() }
            }
        }
    }

    private func load() async {
        let token = UUID()
        guard let epoch = session.listenerEpoch else { return }
        episodeRequest = token
        isLoading = episodes.isEmpty
        async let markers: Void = library.refresh()
        do {
            let response = try await Engine.podcastEpisodes(podcast.id)
            guard !Task.isCancelled, episodeRequest == token, epoch == session.listenerEpoch else { return }
            episodes = response
            if podcast.name.isEmpty, let first = episodes.first { // opened by its link
                podcast = Podcast(id: podcast.id, name: first.podcastName, description: "", artworkUrl: first.artworkUrl, episodeCount: episodes.count)
            }
            errorText = nil
        } catch {
            guard !Task.isCancelled, episodeRequest == token, epoch == session.listenerEpoch else { return }
            if episodes.isEmpty { errorText = error.localizedDescription }
        }
        isLoading = false
        await markers
    }
}

private struct EpisodeRows: View {
    @ObservedObject private var library = PodcastLibrary.shared
    @EnvironmentObject private var player: PlayerController
    @State private var linkCopied = false
    let episodes: [Episode]
    var feed = false

    private func isActive(_ id: String) -> Bool {
        player.current?.isEpisode == true && player.current?.id == id
            && (player.state == .playing || player.state == .paused || player.state == .loading)
    }

    var body: some View {
        ForEach(episodes) { episode in
            let active = isActive(episode.id)
            // A menu may be built after the row. Its label and command must
            // refer to the same snapshot even if a refresh finished meanwhile.
            let displayed = library.shelf
            let progress = displayed?.episodes[episode.id]
            let played = progress?.played == true
            let resume = progress?.resume(episode.durationMs) ?? 0
            HStack(spacing: 8) {
                Button {
                    if isActive(episode.id) {
                        if player.state != .loading { player.togglePlayPause() }
                    } else {
                        player.playEpisode(episode)
                    }
                } label: {
                    HStack(spacing: 12) {
                        VStack(alignment: .leading, spacing: 4) {
                            if feed && !episode.podcastName.isEmpty {
                                Text(episode.podcastName).font(.subheadline).foregroundStyle(.secondary)
                            }
                            Text(episode.title).font(.body).foregroundStyle(.primary)
                            if !episode.description.isEmpty {
                                Text(episode.description).font(.caption).foregroundStyle(.secondary).lineLimit(2)
                            }
                            HStack {
                                if !episode.releaseDate.isEmpty { Text(episode.releaseDate) }
                                if episode.durationMs > 0 { Text(episode.durationText) }
                            }
                            .font(.caption2).foregroundStyle(.secondary)
                            if active {
                                Text(Track.timeText(player.positionMs)).monospacedDigit()
                            } else if played {
                                Label("Played", systemImage: "checkmark.circle")
                            } else if resume > 0 {
                                Text("Resume \(Track.timeText(resume))")
                            }
                        }
                        Spacer(minLength: 4)
                        Image(systemName: active && player.isPlaying ? "pause.circle.fill" : "play.circle.fill")
                            .font(.title2).foregroundStyle(active ? Palette.accent : .secondary)
                            .accessibilityHidden(true)
                    }
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .disabled(active && player.state == .loading)
                .accessibilityHint(active && player.isPlaying ? Text("Pause") : Text("Play"))
                .contextMenu {
                    DeezerLinks.menuItems(kind: "episode", id: episode.id, copied: $linkCopied)
                }
                Menu {
                    if let shelf = displayed {
                        Button(played ? "Mark as unplayed" : "Mark as played") {
                            guard !isActive(episode.id) else { return }
                            library.change(.init(action: played ? "unplayed" : "played", id: episode.id),
                                           from: shelf)
                        }
                        .disabled(active || library.saving)
                    }
                    DeezerLinks.menuItems(kind: "episode", id: episode.id, copied: $linkCopied)
                } label: {
                    Image(systemName: "ellipsis").frame(width: 44, height: 44)
                }
                .accessibilityLabel("More")
            }
            .font(.caption)
        }
        .linkCopiedAlert($linkCopied)
    }
}
