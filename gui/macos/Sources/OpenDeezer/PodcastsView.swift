import SwiftUI

// PodcastsView — the shows this listener follows and their newest episodes
// (DZPodcastLibraryJSON), and the search for others (DZSearchPodcastsJSON). A show
// opens on a page with its episodes (DZPodcastEpisodesJSON), which play via the
// plain stream path (DZPlayEpisode).
struct PodcastsView: View {
    @EnvironmentObject var app: AppState

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 12) {
                Picker(L("Podcasts"), selection: $app.podcastTab) {
                    Text(L("My podcasts")).tag(AppState.PodcastTab.shows)
                    Text(L("Latest episodes")).tag(AppState.PodcastTab.latest)
                    Text(L("Search")).tag(AppState.PodcastTab.search)
                }
                .pickerStyle(.segmented).labelsHidden().frame(maxWidth: 420)
                .onChange(of: app.podcastTab) { _, tab in
                    if tab != .search { app.cancelPodcastSearch() }
                    app.refreshPodcasts(feed: tab == .latest)
                }
                Spacer(minLength: 0)
                if app.podcastSaving { ProgressView().controlSize(.small) }
                Button {
                    if app.podcastTab == .search { app.runPodcastSearch() }
                    app.refreshPodcasts(feed: app.podcastLatest)
                } label: {
                    Label(L("Refresh"), systemImage: "arrow.clockwise").labelStyle(.iconOnly)
                }
                .help(L("Refresh"))
                .disabled(app.podcastSaving || app.podcastFeedLoading || app.podcastsLoading)
            }
            .padding(.horizontal, 24).padding(.top, 18).padding(.bottom, 10)

            if app.podcastTab == .search {
                search
            } else if app.podcastFeedLoading || app.podcastLibraryLoading {
                centered { ProgressView().controlSize(.large).tint(DZ.fill) }
            } else if let shelf = app.podcastShelf {
                if shelf.shows.isEmpty {
                    ContentUnavailableView {
                        Label(L("My podcasts"), systemImage: "mic")
                    } description: {
                        Text(L("Follow a show to see new episodes on this Mac."))
                    } actions: {
                        Button(L("Search podcasts")) { app.podcastTab = .search }
                    }
                } else if app.podcastLatest {
                    latest(shelf)
                } else {
                    grid(shelf.shows.map(\.podcast))
                }
            } else {
                centered { ListFailedNote { app.refreshPodcasts(feed: app.podcastLatest) } }
            }
        }
        .frame(maxHeight: .infinity, alignment: .top)
        .background(DZ.windowBG)
        .onAppear { app.refreshPodcasts(feed: app.podcastLatest) }
        // Another listener follows other shows.
        .onChange(of: app.listenerGen) { app.refreshPodcasts(feed: app.podcastLatest) }
        // This view stays under a show's page, where episodes may have been played.
        .onChange(of: app.path.isEmpty) { _, back in
            if back { app.refreshPodcasts(feed: app.podcastLatest) }
        }
    }

    @ViewBuilder private var search: some View {
        HStack {
            Image(systemName: "magnifyingglass").foregroundStyle(DZ.textSec)
                .accessibilityHidden(true)
            TextField(L("Search podcasts"), text: $app.podcastQuery)
                .textFieldStyle(.plain).foregroundStyle(DZ.textPri)
                .accessibilityLabel(L("Search podcasts"))
                .onSubmit { app.runPodcastSearch() }
        }
        .padding(12)
        .background(DZ.panelBG, in: RoundedRectangle(cornerRadius: 12))
        .padding(.horizontal, 24).padding(.bottom, 10)

        if app.podcastsLoading {
            centered { ProgressView().controlSize(.large).tint(DZ.fill) }
        } else if app.podcastsFailed {
            centered { ListFailedNote { app.runPodcastSearch() } }
        } else if app.podcasts.isEmpty {
            centered {
                VStack(spacing: 8) {
                    Image(systemName: "mic").font(.system(size: 32)).foregroundStyle(DZ.textSec)
                    Text(L("Search for podcasts")).font(.system(size: 14)).foregroundStyle(DZ.textSec)
                }
            }
        } else {
            grid(app.podcasts)
        }
    }

    @ViewBuilder private func latest(_ shelf: PodcastShelf) -> some View {
        if shelf.missing > 0 {
            Text(L("Some shows couldn’t load. Refresh to try again."))
                .foregroundStyle(DZ.textSec).padding(.horizontal, 24).padding(.bottom, 8)
        }
        if let episodes = shelf.latest, !episodes.isEmpty {
            ScrollView { EpisodeRows(episodes: episodes, namesShow: true) }
        } else if shelf.missing == 0 {
            centered { Text(L("No episodes yet")).foregroundStyle(DZ.textSec) }
        }
    }

    private func grid(_ shows: [Podcast]) -> some View {
        ScrollView {
            LazyVGrid(columns: [GridItem(.adaptive(minimum: 170, maximum: 200), spacing: 20)],
                      spacing: 24) {
                ForEach(shows) { p in
                    PodcastCard(podcast: p) { app.openPodcast(p) }
                }
            }
            .padding(.horizontal, 24).padding(.top, 8).padding(.bottom, 24)
        }
    }

    private func centered<C: View>(@ViewBuilder _ content: () -> C) -> some View {
        content().frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

private struct EpisodeRows: View {
    @EnvironmentObject var app: AppState
    let episodes: [Episode]
    var show: Podcast?
    var namesShow = false // episodes of several shows

    var body: some View {
        LazyVStack(spacing: 0) {
            ForEach(episodes) { e in
                let isCurrent = app.isActiveEpisode(e.id)
                EpisodeRow(episode: e, isCurrent: isCurrent, namesShow: namesShow) {
                    if !isCurrent {
                        app.playEpisode(e, of: show)
                    } else if app.state != .loading {
                        app.togglePause()
                    }
                }
                Divider().overlay(DZ.hairline).padding(.leading, 24)
            }
        }
        .padding(.bottom, 24)
    }
}

private struct PodcastCard: View {
    @EnvironmentObject private var app: AppState
    let podcast: Podcast
    let onOpen: () -> Void
    @State private var hover = false

    var body: some View {
        Button(action: onOpen) {
            VStack(alignment: .leading, spacing: 8) {
                Artwork(url: podcast.artworkUrl, size: 170, radius: 8).shadow(radius: 6, y: 4)
                Text(podcast.name).font(.system(size: 13, weight: .medium))
                    .foregroundStyle(DZ.textPri).lineLimit(1)
                Text(podcast.episodeCount > 0 ? Lp("%d episodes", podcast.episodeCount) : L("Podcast"))
                    .font(.caption).foregroundStyle(DZ.textSec)
            }
        }
        .buttonStyle(.plain)
        .scaleEffect(hover ? 1.03 : 1)
        .onHover { h in withAnimation(.easeOut(duration: 0.15)) { hover = h } }
        .contextMenu {
            deezerLinkMenuItems(kind: "show", id: podcast.id, app: app)
        }
    }
}

// PodcastEpisodesView — a show's page: its header + episode list.
struct PodcastEpisodesView: View {
    @EnvironmentObject var app: AppState
    @ObservedObject var page: PodcastPage
    private var show: Podcast { page.show }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 0) {
                header
                if page.loading {
                    HStack { Spacer()
                        ProgressView().controlSize(.large).tint(DZ.fill).padding(40)
                        Spacer() }
                } else if page.failed {
                    ListFailedNote(retry: page.retry)
                } else if page.episodes.isEmpty {
                    Text(L("No episodes yet")).foregroundStyle(DZ.textSec).padding(.horizontal, 24)
                } else {
                    EpisodeRows(episodes: page.episodes, show: show)
                }
            }
        }
        .scrollContentBackground(.hidden)
        .background(DZ.windowBG)
        .onAppear { app.refreshPodcasts() } // followed or not, and what was played
    }

    private var header: some View {
        HStack(alignment: .bottom, spacing: 20) {
            Artwork(url: show.artworkUrl, size: 140, radius: 10).shadow(radius: 14, y: 6)
            VStack(alignment: .leading, spacing: 8) {
                Text(L("Podcast")).font(.system(size: 11, weight: .bold)).textCase(.uppercase)
                    .foregroundStyle(DZ.textSec)
                Text(show.name).font(.system(size: 30, weight: .bold))
                    .foregroundStyle(DZ.textPri).lineLimit(2)
                if !show.description.isEmpty {
                    Text(show.description)
                        .font(.system(size: 12)).foregroundStyle(DZ.textSec).lineLimit(3)
                }
                HStack(spacing: 8) {
                    follow
                    DeezerLinkButtons(kind: "show", id: show.id)
                }
            }
            Spacer()
        }
        .padding(24)
    }

    @ViewBuilder private var follow: some View {
        if let shelf = app.podcastShelf {
            // A link has only the id of a show: it cannot be kept under a name.
            if !show.name.isEmpty {
                let following = shelf.follows(show.id)
                Button {
                    let item = PodcastShelf.Show(id: show.id, name: show.name, artworkUrl: show.artworkUrl)
                    app.changePodcast(.init(action: following ? "unfollow" : "follow", show: item), from: shelf)
                } label: {
                    Label(following ? L("Unfollow") : L("Follow"), systemImage: following ? "checkmark" : "plus")
                }
                .buttonStyle(.glass)
                .disabled(app.podcastSaving)
            }
        } else if !app.podcastLibraryLoading {
            Button { app.refreshPodcasts() } label: {
                Label(L("Refresh"), systemImage: "arrow.clockwise")
            }
            .buttonStyle(.glass)
        }
    }
}

private struct EpisodeRow: View {
    @EnvironmentObject var app: AppState
    let episode: Episode
    let isCurrent: Bool
    let namesShow: Bool
    let onPlay: () -> Void
    @State private var hover = false

    private var meta: String {
        var parts: [String] = []
        if namesShow, let name = episode.podcastName { parts.append(name) }
        if let progress = app.podcastShelf?.episodes[episode.id] {
            if progress.played == true { parts.append(L("Played")) }
            else if progress.resume(episode.durationMs) > 0 && !isCurrent {
                parts.append(Lf("Resume %@", Track.timeText(progress.resume(episode.durationMs))))
            }
        }
        if !episode.releaseDate.isEmpty { parts.append(episode.releaseDate) }
        if episode.durationMs > 0 { parts.append(episode.durationText) }
        return parts.joined(separator: " · ")
    }

    var body: some View {
        HStack(spacing: 12) {
            HStack(spacing: 12) {
                Image(systemName: isCurrent ? "waveform" : (hover ? "play.fill" : "play"))
                    .foregroundStyle(isCurrent ? DZ.accent : DZ.textSec)
                    .frame(width: 28)
                    .accessibilityHidden(true)
                Artwork(url: episode.artworkUrl, size: 44, radius: 5)
                VStack(alignment: .leading, spacing: 2) {
                    Text(episode.title).lineLimit(1)
                        .foregroundStyle(isCurrent ? DZ.accent : DZ.textPri)
                        .fontWeight(isCurrent ? .semibold : .regular)
                    if !meta.isEmpty {
                        Text(meta).font(.caption).foregroundStyle(DZ.textSec).lineLimit(1)
                    }
                    if !episode.description.isEmpty {
                        Text(episode.description)
                            .font(.caption2).foregroundStyle(DZ.textSec).lineLimit(2)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .padding(.leading, 24).padding(.vertical, 8)
            .contentShape(Rectangle())
            .rowButton(isCurrent: isCurrent, action: onPlay)
            if let shelf = app.podcastShelf { played(shelf) }
        }
        .font(.system(size: 13))
        .padding(.trailing, 24)
        .background(isCurrent ? DZ.nowTint : (hover ? DZ.hover : .clear))
        .contentShape(Rectangle())
        .onHover { h in withAnimation(.easeOut(duration: 0.12)) { hover = h } }
        .contextMenu {
            deezerLinkMenuItems(kind: "episode", id: episode.id, app: app)
        }
    }

    // While it plays, the player keeps this mark.
    private func played(_ shelf: PodcastShelf) -> some View {
        let played = shelf.episodes[episode.id]?.played == true
        let label = played ? L("Mark as unplayed") : L("Mark as played")
        return Button {
            app.changePodcast(.init(action: played ? "unplayed" : "played", id: episode.id), from: shelf)
        } label: {
            Image(systemName: played ? "checkmark.circle.fill" : "circle")
                .foregroundStyle(played ? DZ.accent : DZ.textSec)
                .frame(width: 28, height: 28)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain).help(label)
        .accessibilityLabel("\(label), \(episode.title)")
        .disabled(app.podcastSaving || isCurrent)
    }
}
