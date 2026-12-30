import SwiftUI

/// Shown when the saved-ARL login fails because the device is offline (engine
/// login-error kind 2) rather than because the ARL expired. Keeps the session
/// (the ARL stays saved) and offers a Retry that re-runs the login. While the
/// engine runs in offline mode and the stream cache holds songs, they are listed
/// under it and play from here; nothing else of the app is reachable.
struct NoInternetView: View {
    @EnvironmentObject private var session: SessionStore
    @EnvironmentObject private var player: PlayerController
    @State private var isRetrying = false
    /// The cached songs as queue tracks. Empty unless the engine is in offline
    /// mode with songs in its cache; while empty this is the plain retry screen.
    @State private var cached: [Track] = []
    @State private var cacheRevision = 0

    var body: some View {
        ZStack {
            Color(.systemBackground).ignoresSafeArea()
            if cached.isEmpty {
                VStack(spacing: 20) {
                    Spacer()
                    notice
                    Spacer()
                    retryButton
                        .padding(.bottom, 32)
                }
            } else {
                ScrollView {
                    VStack(spacing: 20) {
                        notice
                        retryButton
                        cachedTracks
                            .padding(.top, 12)
                    }
                    .padding(.top, 32)
                    .padding(.bottom, 24)
                }
                .safeAreaInset(edge: .bottom, spacing: 0) {
                    if player.hasNowPlaying {
                        MiniPlayerView(onOpen: nil)
                            .padding(.horizontal, 8)
                            .padding(.bottom, 6)
                            .transition(.move(edge: .bottom).combined(with: .opacity))
                    }
                }
                .motion(.spring(response: 0.4, dampingFraction: 0.85), value: player.hasNowPlaying)
            }
        }
        .onChange(of: session.savedOwner) { cacheRevision += 1 }
        .task(id: cacheRevision) {
            cached = []
            await loadCached()
        }
    }

    @ViewBuilder private var notice: some View {
        Image(systemName: "wifi.slash")
            .font(.largeTitle)
            .foregroundStyle(.secondary)
            .accessibilityHidden(true)
        Text("No Internet Connection")
            .font(.title2.bold())
        Text("Check your connection and try again.")
            .font(.subheadline)
            .foregroundStyle(.secondary)
            .multilineTextAlignment(.center)
            .padding(.horizontal, 36)
    }

    private var retryButton: some View {
        VStack(spacing: 16) {
            if !session.savedOwner.isEmpty {
                SavedListsButton(offline: true) { cacheRevision += 1 }.disabled(isRetrying)
            }
            retryLogin
        }
    }

    private var retryLogin: some View {
        Button {
            guard !isRetrying else { return }
            Task {
                isRetrying = true
                await session.retrySavedLogin()
                isRetrying = false
                // Back online, the song keeps playing into the app. On the login
                // screen nothing could pause it, so it stops there.
                if session.phase == .loggedOut, player.hasNowPlaying { player.stopPlayback() }
            }
        } label: {
            HStack(spacing: 8) {
                if isRetrying { ProgressView().tint(.white) }
                Text("Retry")
            }
            .frame(maxWidth: 360, minHeight: 32)
        }
        .glassButton(prominent: true)
        .tint(Palette.fill)
        .disabled(isRetrying)
        .padding(.horizontal, 48)
    }

    private var cachedTracks: some View {
        VStack(alignment: .leading, spacing: 6) {
            SectionHeader(title: "Cached tracks")
            Text("These songs are kept on this device and play without a connection.")
                .font(.footnote)
                .foregroundStyle(.secondary)
                .padding(.horizontal, 20)
            LazyVStack(spacing: 0) {
                ForEach(Array(cached.enumerated()), id: \.element.id) { index, track in
                    Button {
                        player.playQueue(cached, startAt: index)
                    } label: {
                        row(track)
                    }
                    .buttonStyle(.plain)
                }
            }
            .padding(.top, 6)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func row(_ track: Track) -> some View {
        let isCurrent = player.current?.id == track.id
        return HStack(spacing: 12) {
            VStack(alignment: .leading, spacing: 2) {
                Text(track.name)
                    .font(.body)
                    .lineLimit(1)
                    .foregroundStyle(isCurrent ? Palette.accent : .primary)
                if !track.artistLine.isEmpty {
                    Text(track.artistLine)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }
            }
            Spacer()
            if isCurrent && player.isPlaying {
                Image(systemName: "speaker.wave.2.fill")
                    .foregroundStyle(Palette.accent)
                    .font(.caption)
                    .accessibilityLabel("Playing")
            } else if track.durationMs > 0 {
                Text(track.durationText)
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
        }
        .padding(.horizontal, 20)
        .padding(.vertical, 8)
        .contentShape(Rectangle())
    }

    /// Lists the cache when the engine started without a network. A song cached
    /// in two formats is listed once, and one cached before 4.0 has no title: it
    /// shows its id, as in Settings.
    private func loadCached() async {
        guard Engine.offlineMode() else { return }
        var seen = Set<String>()
        let tracks = await Engine.cachedSongs()
            .filter { seen.insert($0.id).inserted }
            .map { song in
                Track(id: song.id, name: song.title.isEmpty ? song.id : song.title,
                      durationMs: song.durationMs ?? 0, artistLine: song.artist)
            }
        guard !Task.isCancelled else { return }
        guard !tracks.isEmpty else { return }
        // The poll loop normally starts after login; it's what advances the queue.
        player.start()
        cached = tracks
    }
}
