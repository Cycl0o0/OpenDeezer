import SwiftUI

/// Full-screen Now Playing sheet: big artwork, Liquid-Glass transport,
/// scrubber, shuffle/repeat, like, lyrics and the Connect device picker.
/// On an iPad it fills the window, with the lyrics or Up Next beside the player.
struct NowPlayingView: View {
    @EnvironmentObject private var player: PlayerController
    @EnvironmentObject private var library: LibraryStore
    @EnvironmentObject private var session: SessionStore
    @EnvironmentObject private var downloads: DownloadStore
    @Environment(\.dismiss) private var dismiss

    @ObservedObject private var navigation = Navigation.shared
    @Environment(\.horizontalSizeClass) private var widthClass
    @Environment(\.verticalSizeClass) private var heightClass
    @State private var isScrubbing = false
    @State private var scrubValue: Double = 0
    @State private var details: Track?
    @State private var linkCopied = false
    /// The panel to bring back once there is room beside the player again.
    @State private var hiddenPanel: Navigation.Panel?

    private var sideBySide: Bool { widthClass == .regular && heightClass == .regular }

    var body: some View {
        HStack(spacing: 0) {
            playerPage
            if sideBySide, let panel = navigation.panel {
                Divider().ignoresSafeArea()
                panelView(panel, beside: true)
            }
        }
        .sheet(item: Binding(get: { sideBySide ? nil : navigation.panel }, set: { if !sideBySide { navigation.panel = $0 } })) { panel in
            panelView(panel, beside: false).modifier(QueueEndedAlert())
        }
        .sheet(isPresented: $navigation.showDevices) {
            DevicePickerView().modifier(QueueEndedAlert())
        }
        .sheet(item: $details) { SongDetailsSheet(track: $0).modifier(QueueEndedAlert()) }
        .downloadWarning(downloads)
        .modifier(QueueEndedAlert(isOnTop: (sideBySide || navigation.panel == nil) && !navigation.showDevices && details == nil && !downloads.isAsking))
        .onAppear {
            if sideBySide, navigation.panel == nil { navigation.panel = .queue }
        }
        .onChange(of: sideBySide) { _, beside in
            // Hidden, rather than a sheet nobody asked for. The width can also be
            // that of an iPhone for an instant while the player opens.
            if beside {
                navigation.panel = navigation.panel ?? hiddenPanel
                hiddenPanel = nil
            } else {
                hiddenPanel = navigation.panel
                navigation.panel = nil
            }
        }
        .onChange(of: player.hasNowPlaying) { _, hasNowPlaying in
            if !hasNowPlaying { dismiss() }
        }
        // Re-sync liked ids from server truth when the player opens so the heart
        // is accurate for the current (and every) track.
        .task { await library.refreshFavoriteIDs() }
    }

    @ViewBuilder private func panelView(_ panel: Navigation.Panel, beside: Bool) -> some View {
        switch panel {
        case .lyrics:
            if let track = player.current { LyricsView(track: track, isPanel: beside) }
        case .queue:
            if beside {
                UpNextView(isPanel: true)
            } else {
                UpNextView()
                    .presentationDetents([.medium, .large])
                    .presentationDragIndicator(.visible)
            }
        }
    }

    private var playerPage: some View {
        NavigationStack {
            GeometryReader { geo in
                ScrollView(showsIndicators: false) {
                    VStack(spacing: 0) {
                        if sideBySide { Spacer(minLength: 0) }

                        artwork(size: artworkSize(in: geo.size))
                            .padding(.top, 12)

                        titleRow
                            .padding(.top, 28)
                            .padding(.horizontal, 28)

                        if !player.connectedDeviceAddr.isEmpty {
                            castingBanner
                                .padding(.top, 16)
                                .padding(.horizontal, 28)
                        }

                        scrubber
                            .padding(.top, 18)
                            .padding(.horizontal, 28)

                        transport
                            .padding(.top, 22)
                            .padding(.horizontal, 12)

                        volumeRow
                            .padding(.top, 26)
                            .padding(.horizontal, 28)

                        Spacer(minLength: 16)

                        bottomBar
                            .padding(.horizontal, 28)
                            .padding(.bottom, 8)
                    }
                    .frame(maxWidth: 560, minHeight: geo.size.height)
                    .frame(maxWidth: .infinity)
                }
            }
            .background { ArtworkBackdrop(artwork: player.artwork) }
            .toolbar {
                ToolbarItem(placement: .topBarLeading) {
                    Button {
                        dismiss()
                    } label: {
                        Image(systemName: "chevron.down")
                            .font(.headline)
                    }
                    .accessibilityLabel("Done")
                }
                if !player.connectedDeviceAddr.isEmpty {
                    ToolbarItem(placement: .principal) {
                        Label("Connect", systemImage: "hifispeaker.fill")
                            .font(.caption.weight(.semibold))
                            .foregroundStyle(Palette.accent)
                    }
                }
                ToolbarItem(placement: .topBarTrailing) {
                    trackMenu
                }
            }
        }
    }

    /// Explicit "Playing on <device>" indicator with a Play-here shortcut, shown
    /// while routed to a Connect device (beyond the small toolbar Connect label).
    private var castingBanner: some View {
        ViewThatFits(in: .horizontal) {
            HStack(spacing: 12) { castingDevice; Spacer(minLength: 0); playHereButton }
            VStack(alignment: .leading, spacing: 8) { castingDevice; playHereButton } // large text
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, 16)
        .padding(.vertical, 8)
        .background(Color(.secondarySystemFill), in: RoundedRectangle(cornerRadius: 18))
        .accessibilityElement(children: .contain) // keeps "Play here" within reach
    }

    private var castingDevice: some View {
        HStack(spacing: 12) {
            Image(systemName: "hifispeaker.2.fill")
                .font(.title3)
                .foregroundStyle(Palette.accent)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 1) {
                Text("Playing on")
                    .font(.caption)
                    .foregroundStyle(Palette.onArtwork)
                Text(player.connectedDeviceLabel)
                    .font(.subheadline.weight(.semibold))
                    .lineLimit(1)
            }
        }
        .accessibilityElement(children: .combine)
    }

    private var playHereButton: some View {
        Button {
            Task { await player.disconnect() }
        } label: {
            Text("Play here")
                .font(.subheadline.weight(.semibold))
                .lineLimit(1)
                .frame(minHeight: 30)
        }
        .buttonStyle(.borderedProminent)
        .tint(Palette.fill)
    }

    // MARK: - Sections

    @ViewBuilder private func artwork(size: CGFloat) -> some View {
        RemoteArtwork(url: player.current?.artworkUrl ?? "", cornerRadius: 16)
            .frame(width: size, height: size)
            .shadow(color: .black.opacity(0.35), radius: 24, y: 12)
    }

    private var titleRow: some View {
        HStack(alignment: .center) {
            VStack(alignment: .leading, spacing: 4) {
                HStack(spacing: 6) {
                    Text(player.current?.name ?? "")
                        .font(.title3.weight(.bold))
                        .lineLimit(1)
                    if player.current?.explicit == true {
                        ExplicitBadge()
                    }
                    if player.isPreview {
                        PreviewBadge()
                    }
                }
                Text(player.current?.artistLine ?? "")
                    .font(.subheadline)
                    .foregroundStyle(Palette.onArtwork)
                    .lineLimit(1)
                if player.state == .errored {
                    Text("Couldn't play this track")
                        .font(.subheadline)
                        .foregroundStyle(.red)
                        .lineLimit(2)
                }
            }
            Spacer()
            Button {
                if let track = player.current { library.toggleFavorite(track) }
            } label: {
                Image(systemName: isFavorite ? "heart.fill" : "heart")
                    .font(.title3)
                    .foregroundStyle(Palette.accent)
                    .tapTarget()
            }
            .accessibilityLabel(isFavorite ? String(localized: "Unlike") : String(localized: "Like"))
        }
    }

    private var scrubber: some View {
        VStack(spacing: 4) {
            Slider(
                value: Binding(
                    get: { isScrubbing ? scrubValue : Double(player.positionMs) },
                    set: { scrubValue = $0 }
                ),
                in: 0...max(Double(player.durationMs), 1),
                onEditingChanged: { editing in
                    if editing {
                        isScrubbing = true
                        scrubValue = Double(player.positionMs)
                    } else {
                        player.seek(to: Int64(scrubValue))
                        isScrubbing = false
                    }
                }
            )
            .tint(Palette.fill)
            .accessibilityLabel("Playback position")
            .accessibilityValue(String(localized: "\(Track.timeText(isScrubbing ? Int64(scrubValue) : player.positionMs)) of \(Track.timeText(player.durationMs))"))

            HStack {
                Text(Track.timeText(isScrubbing ? Int64(scrubValue) : player.positionMs))
                Spacer()
                if player.state == .loading {
                    HStack(spacing: 5) {
                        ProgressView()
                            .controlSize(.mini)
                        Text("Buffering…")
                    }
                    .foregroundStyle(Palette.accent)
                } else if !player.formatLabel.isEmpty {
                    Text(player.formatLabel)
                }
                Spacer()
                Text(Track.timeText(player.durationMs))
            }
            .font(.caption.monospacedDigit())
            .foregroundStyle(Palette.onArtwork)
        }
        .environment(\.layoutDirection, .leftToRight) // time runs left to right in every language
    }

    private var transport: some View {
        HStack(spacing: 0) {
            if player.hasEpisodeSpeed {
                speedMenu
            } else {
                Button { player.toggleShuffle() } label: {
                    Image(systemName: "shuffle")
                        .font(.title3)
                        .foregroundStyle(player.isShuffle ? Palette.accent : Palette.onArtwork)
                        .frame(maxWidth: .infinity, minHeight: 44)
                        .contentShape(Rectangle())
                }
                .disabled(player.queue.count < 2 && !player.deviceHasOwnMusic)
                .accessibilityLabel("Shuffle")
                .accessibilityAddTraits(player.isShuffle ? .isSelected : [])
            }
            Button { if player.current?.isEpisode == true { player.skipEpisode(-15) } else { player.previous() } } label: {
                Image(systemName: player.current?.isEpisode == true ? "gobackward.15" : "backward.fill")
                    .font(.title)
                    .frame(maxWidth: .infinity, minHeight: 44)
                    .contentShape(Rectangle())
            }
            .disabled(player.current?.isEpisode == true && !player.canSkipEpisode)
            .accessibilityLabel(player.current?.isEpisode == true ? Text("Back 15 seconds") : Text("Previous"))
            Button { player.togglePlayPause() } label: {
                Group {
                    if player.state == .loading {
                        ProgressView()
                    } else {
                        Image(systemName: player.isPlaying ? "pause.fill" : "play.fill")
                            .font(.largeTitle)
                    }
                }
                .frame(width: 72, height: 72)
                .contentShape(Circle())
            }
            .glassCircle(interactive: true)
            .disabled(player.state == .loading)
            .accessibilityLabel(playPauseAccessibilityLabel)
            Button { if player.current?.isEpisode == true { player.skipEpisode(30) } else { player.next() } } label: {
                Image(systemName: player.current?.isEpisode == true ? "goforward.30" : "forward.fill")
                    .font(.title)
                    .frame(maxWidth: .infinity, minHeight: 44)
                    .contentShape(Rectangle())
            }
            .disabled(player.current?.isEpisode == true ? !player.canSkipEpisode : !player.canGoNext)
            .accessibilityLabel(player.current?.isEpisode == true ? Text("Forward 30 seconds") : Text("Next"))
            Button { player.cycleRepeat() } label: {
                Image(systemName: player.repeatMode.systemImage)
                    .font(.title3)
                    .foregroundStyle(player.repeatMode == .off ? Palette.onArtwork : Palette.accent)
                    .frame(maxWidth: .infinity, minHeight: 44)
                    .contentShape(Rectangle())
            }
            .disabled(player.queue.isEmpty || player.deviceHasOwnMusic)
            .accessibilityLabel("Repeat")
            .accessibilityValue(player.repeatMode.accessibilityValue)
            .accessibilityAddTraits(player.repeatMode == .off ? [] : .isSelected)
        }
        .buttonStyle(.plain)
        .foregroundStyle(.primary)
        .dynamicTypeSize(...DynamicTypeSize.accessibility1) // five controls share one row
        .environment(\.layoutDirection, .leftToRight) // so that "next" still points forward
    }

    /// Where shuffle is for songs: an episode is not in a queue, but it has a speed.
    private var speedMenu: some View {
        Menu {
            Picker("Playback speed", selection: Binding(get: { player.episodeSpeed },
                                                        set: { player.setEpisodeSpeed($0) })) {
                ForEach(PlayerController.episodeSpeeds, id: \.self) {
                    Text(verbatim: PlayerController.speedText($0)).tag($0)
                }
            }
        } label: {
            Text(verbatim: PlayerController.speedText(player.episodeSpeed))
                .font(.headline).monospacedDigit().lineLimit(1).minimumScaleFactor(0.7)
                .foregroundStyle(player.episodeSpeed == 1 ? Palette.onArtwork : Palette.accent)
                .frame(maxWidth: .infinity, minHeight: 44)
                .contentShape(Rectangle())
        }
        .accessibilityLabel("Playback speed")
        .accessibilityValue(PlayerController.speedText(player.episodeSpeed))
    }

    /// The volume of the Connect device, or of this one.
    private var volumeRow: some View {
        VStack(spacing: 8) {
            HStack(spacing: 10) {
                Image(systemName: "speaker.fill")
                    .font(.caption)
                    .foregroundStyle(Palette.onArtwork)
                    .accessibilityHidden(true)
                if player.connectedDeviceAddr.isEmpty {
                    SystemVolumeSlider().frame(height: 44)
                } else {
                    Slider(value: Binding(get: { player.volume }, set: { player.setVolume($0) }), in: 0...1)
                        .tint(Palette.fill)
                        .accessibilityLabel("Volume")
                }
                Image(systemName: "speaker.wave.3.fill")
                    .font(.caption)
                    .foregroundStyle(Palette.onArtwork)
                    .accessibilityHidden(true)
            }
            // A remote cannot reach the system volume: it turns down the player itself.
            if player.connectedDeviceAddr.isEmpty, player.volume < 0.995 {
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: 12) { loweredNote; restoreVolumeButton }
                    VStack(spacing: 0) { loweredNote; restoreVolumeButton } // large text
                }
                .font(.footnote)
            }
        }
    }

    private var loweredNote: some View {
        Text("A remote lowered the volume to \(Int((player.volume * 100).rounded()))%")
            .foregroundStyle(Palette.onArtwork)
            .multilineTextAlignment(.center)
    }

    private var restoreVolumeButton: some View {
        Button("Restore") { player.setVolume(1) }
            .fontWeight(.semibold)
            .foregroundStyle(Palette.accent)
            .tapTarget()
    }

    private var bottomBar: some View {
        HStack {
            Button { navigation.toggle(.lyrics) } label: {
                Image(systemName: "quote.bubble")
                    .font(.title3)
                    .foregroundStyle(isBeside(.lyrics) ? Palette.accent : .primary)
                    .frame(width: 44, height: 44)
                    .contentShape(Rectangle())
            }
            .accessibilityLabel("Lyrics")
            .accessibilityAddTraits(isBeside(.lyrics) ? .isSelected : [])
            Spacer()
            Button { navigation.toggle(.queue) } label: {
                Image(systemName: "list.bullet")
                    .font(.title3)
                    .foregroundStyle(isBeside(.queue) ? Palette.accent : .primary)
                    .frame(width: 44, height: 44)
                    .contentShape(Rectangle())
            }
            .accessibilityLabel("Up Next")
            .accessibilityAddTraits(isBeside(.queue) ? .isSelected : [])
            Spacer()
            if player.connectedDeviceAddr.isEmpty {
                AirPlayButton().frame(width: 44, height: 44)
                Spacer()
            }
            Button { navigation.showDevices = true } label: {
                Image(systemName: player.connectedDeviceAddr.isEmpty ? "hifispeaker" : "hifispeaker.fill")
                    .font(.title3)
                    .foregroundStyle(player.connectedDeviceAddr.isEmpty ? .primary : Palette.accent)
                    .frame(width: 44, height: 44)
                    .contentShape(Rectangle())
            }
            .accessibilityLabel("Devices")
        }
        .foregroundStyle(.primary)
        .dynamicTypeSize(...DynamicTypeSize.accessibility1)
        .glassCard(cornerRadius: 22)
        .padding(.horizontal, 4)
    }

    /// Overflow menu for the current track: the link to its page, offline caching and
    /// download (premium-only, like in the lists), its album and its details.
    @ViewBuilder private var trackMenu: some View {
        Menu {
            if let track = player.current {
                DeezerLinks.menuItems(
                    kind: track.isEpisode ? "episode" : "track",
                    id: track.id,
                    copied: $linkCopied
                )
                if session.account?.premium == true {
                    if downloads.isOffline(track.id) {
                        Label("Available Offline", systemImage: "checkmark.circle.fill")
                    } else {
                        Button {
                            downloads.downloadForOffline(track, isPremium: true)
                        } label: {
                            Label("Download for Offline", systemImage: "arrow.down.circle")
                        }
                    }
                    Button {
                        downloads.download(track, isPremium: true)
                    } label: {
                        Label("Download", systemImage: "square.and.arrow.down")
                    }
                }
            }
            if isSong, let track = player.current { SongPlaceItems(track: track, details: $details) }
        } label: {
            Image(systemName: "ellipsis.circle").font(.headline)
        }
        .accessibilityLabel("More")
        .disabled(player.current == nil)
        .linkCopiedAlert($linkCopied)
    }

    private var isSong: Bool { player.currentIsSong }

    private func isBeside(_ panel: Navigation.Panel) -> Bool { sideBySide && navigation.panel == panel }

    private var isFavorite: Bool {
        player.current.map { library.isFavorite($0.id) } ?? false
    }

    private var playPauseAccessibilityLabel: String {
        if player.state == .loading { return String(localized: "Loading") }
        if player.state == .errored { return String(localized: "Retry") }
        return player.isPlaying ? String(localized: "Pause") : String(localized: "Play")
    }

    private func artworkSize(in size: CGSize) -> CGFloat {
        let width = max(size.width - 64, 160)
        let height = min(max(size.height * 0.42, 180), sideBySide ? 480 : 360)
        return min(width, height)
    }
}

/// Small outlined "E" badge for explicit tracks, reused across list rows.
struct ExplicitBadge: View {
    var body: some View {
        Text("E")
            .font(.caption2.bold())
            .foregroundStyle(.secondary)
            .padding(.horizontal, 4)
            .padding(.vertical, 1)
            .background(RoundedRectangle(cornerRadius: 3).stroke(Color.secondary, lineWidth: 1))
            .accessibilityLabel("Explicit")
    }
}

/// Accent "Preview" pill shown when the engine served Deezer's 30-second
/// preview for the current track (the rare Free-account fallback).
struct PreviewBadge: View {
    var body: some View {
        Text("Preview")
            .font(.caption2.weight(.semibold))
            .foregroundStyle(Palette.accent)
            .padding(.horizontal, 6)
            .padding(.vertical, 1)
            .background(Palette.accent.opacity(0.15), in: Capsule())
    }
}
