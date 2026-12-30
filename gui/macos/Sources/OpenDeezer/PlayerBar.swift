import SwiftUI

// PlayerBar — the floating Apple-Music-style transport bar: controls left,
// now-playing centre with a thin scrubber, utilities right.
struct PlayerBar: View {
    @EnvironmentObject var app: AppState

    private var isPlaying: Bool { app.state == .playing }
    // An episode is not in a queue: its bar goes back and forward in it instead. A device
    // with its own music has a next song, whatever was playing here.
    private var skips: Bool { app.playingEpisode && !app.deviceHasOwnMusic }

    var body: some View {
        // Liquid Glass (macOS 26): the bar is one glass surface; the play button
        // is its own tinted, interactive glass shape that morphs within the
        // container.
        GlassEffectContainer(spacing: 18) {
            // One row when it fits; two in a narrow window or beside a panel, so that
            // the title and the scrubber keep a usable width.
            ViewThatFits(in: .horizontal) {
                HStack(spacing: 16) {
                    transport.frame(width: 230, alignment: .leading)
                    castingChip
                    Spacer(minLength: 0)
                    nowPlaying.frame(minWidth: 220, idealWidth: 220, maxWidth: 420)
                    Spacer(minLength: 0)
                    utilities().frame(width: 316, alignment: .trailing)
                }
                .frame(height: 66)
                twoRows(utilities())
                twoRows(utilities(all: false), chipAbove: true)
            }
            .padding(.horizontal, 18)
            .glassEffect(.regular, in: RoundedRectangle(cornerRadius: 22))
            // Swallow clicks so they don't fall through to the track list behind.
            .contentShape(RoundedRectangle(cornerRadius: 22))
        }
    }

    private func twoRows(_ utilities: some View, chipAbove: Bool = false) -> some View {
        VStack(spacing: 6) {
            nowPlaying
            if chipAbove { castingChip }
            HStack(spacing: 16) {
                transport
                Spacer(minLength: 0)
                if !chipAbove { castingChip.layoutPriority(1) }
                Spacer(minLength: 0)
                utilities
            }
        }
        .padding(.vertical, 10)
    }

    private var transport: some View {
        HStack(spacing: 18) {
            iconButton(app.shuffle ? "shuffle.circle.fill" : "shuffle",
                       tint: app.shuffle ? DZ.accent : DZ.textSec) { app.setShuffle(!app.shuffle) }
                .accessibilityLabel(L("Shuffle"))
                .accessibilityValue(app.shuffle ? L("On") : L("Off"))
            if skips {
                iconButton("gobackward.15", size: 16, tint: DZ.textPri) {
                    app.seek(toMs: app.positionMs - 15_000)
                }
                .disabled(app.durationMs <= 0 || app.isConnectedRemote || app.state == .stopped)
                .help(L("Back 15 seconds")).accessibilityLabel(L("Back 15 seconds"))
            } else {
                iconButton("backward.fill", size: 16, tint: DZ.textPri) { app.prev() }
                    .accessibilityLabel(L("Previous"))
            }
            Button { app.togglePause() } label: {
                Image(systemName: isPlaying ? "pause.fill" : "play.fill")
                    .font(.system(size: 18, weight: .bold))
                    .foregroundStyle(.white)
                    .frame(width: 40, height: 40)
                    .glassEffect(.regular.tint(DZ.fill).interactive(), in: Circle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel(app.state == .errored ? L("Retry") : (isPlaying ? L("Pause") : L("Play")))
            if skips {
                iconButton("goforward.30", size: 16, tint: DZ.textPri) {
                    app.seek(toMs: app.positionMs + 30_000)
                }
                .disabled(app.durationMs <= 0 || app.isConnectedRemote || app.state == .stopped)
                .help(L("Forward 30 seconds")).accessibilityLabel(L("Forward 30 seconds"))
            } else {
                iconButton("forward.fill", size: 16, tint: DZ.textPri) { app.next() }
                    .accessibilityLabel(L("Next"))
            }
            iconButton(app.repeatMode == .one ? "repeat.1" : "repeat",
                       tint: app.repeatMode == .off ? DZ.textSec : DZ.accent) {
                app.cycleRepeat()
            }
            .accessibilityLabel(L("Repeat"))
            .accessibilityValue(repeatValueLabel)
        }
        .fixedSize()
        .environment(\.layoutDirection, .leftToRight) // so that "next" still points forward
    }

    // VoiceOver value for the repeat control's current mode.
    private var repeatValueLabel: String {
        switch app.repeatMode {
        case .off: return L("Off")
        case .all: return L("All")
        case .one: return L("One")
        }
    }

    // Casting chip: shown only while routed to a Connect device. Names the device
    // and offers a one-click "Play here" that returns playback to this computer
    // (the engine resumes locally). Kept truthful by the tick's connectedDevice
    // mirror, so it also appears/updates when another client changes the route.
    @ViewBuilder private var castingChip: some View {
        if app.isConnectedRemote {
            HStack(spacing: 8) {
                Image(systemName: "wave.3.right")
                    .font(.system(size: 11)).foregroundStyle(DZ.accent)
                    .accessibilityHidden(true)
                ViewThatFits(in: .horizontal) {
                    Text(Lf("Playing on %@", app.connectedDeviceName))
                    Text(app.connectedDeviceName) // the name matters most in a narrow bar
                }
                .font(.system(size: 11, weight: .medium)).foregroundStyle(DZ.textPri)
                .lineLimit(1)
                Button { app.disconnectDevice() } label: {
                    Text(L("Play here"))
                        .font(.system(size: 11, weight: .semibold)).foregroundStyle(DZ.accent)
                        .fixedSize()
                }
                .buttonStyle(.plain)
                .help(L("Play here"))
                .accessibilityLabel(L("Play here"))
            }
            .padding(.horizontal, 10).padding(.vertical, 6)
            .background(DZ.nowTint, in: Capsule())
        }
    }

    private var nowPlaying: some View {
        HStack(spacing: 10) {
            Artwork(url: app.current?.artworkUrl ?? "", size: 40, radius: 5)
            VStack(spacing: 3) {
                HStack(spacing: 5) {
                    if app.current?.explicit == true { ExplicitBadge() }
                    Text(app.current?.name ?? L("Nothing playing"))
                        .font(.system(size: 12, weight: .semibold)).foregroundStyle(DZ.textPri)
                        .lineLimit(1)
                    if let c = app.current, app.isOffline(c) { OfflineBadge() }
                }
                HStack(spacing: 6) {
                    Text(subtitleText)
                        .font(.system(size: 11))
                        .foregroundStyle(app.state == .errored ? Color.red : DZ.textSec)
                        .lineLimit(1)
                    if app.current != nil && !app.outputFormat.isEmpty {
                        Text(app.outputFormat)
                            .font(.system(size: 11, weight: .semibold))
                            .foregroundStyle(DZ.textPri)
                            .padding(.horizontal, 5).padding(.vertical, 1)
                            .background(DZ.nowTint, in: Capsule())
                    }
                    // 30-second preview fallback (see Core.isPreview / AppState).
                    if app.current != nil && app.isPreview {
                        Text(L("Preview"))
                            .font(.system(size: 11, weight: .semibold))
                            .foregroundStyle(DZ.textPri)
                            .padding(.horizontal, 5).padding(.vertical, 1)
                            .overlay(Capsule().strokeBorder(DZ.textSec))
                    }
                }
                // As an overlay: the bar does not measure itself again each time it moves.
                Color.clear.frame(height: 12).overlay { Scrubber(clock: app.clock) }
            }
        }
        // Now-Playing quick actions: cache the current track for offline (premium-
        // gated like the download action) and jump to the Up-Next editor.
        .contextMenu {
            if let c = app.current, !c.id.isEmpty {
                deezerLinkMenuItems(
                    kind: app.playingEpisode ? "episode" : "track",
                    id: c.id,
                    app: app
                )
                Divider()
            }
            if let c = app.current, !app.playingEpisode {
                Button { app.downloadForOffline(c) } label: {
                    Label(L("Download for offline"), systemImage: "arrow.down.circle.dotted")
                }
                .disabled(!app.isPremium)
                .help(app.isPremium ? L("Download for offline") : L("Requires a paid Deezer plan"))
                SongPlaceItems(track: c)
            }
            Button { app.panel = .queue } label: {
                Label(L("Up Next"), systemImage: "list.bullet")
            }
        }
    }

    private var subtitleText: String {
        if app.state == .errored { return L("Couldn't play this track") }
        guard let c = app.current else { return "" }
        return c.albumName.isEmpty ? c.artistLine : "\(c.artistLine) — \(c.albumName)"
    }

    // `all` is false where the bar is at its narrowest: the rest is in the Playback menu.
    private func utilities(all: Bool = true) -> some View {
        HStack(spacing: 14) {
            if app.hasEpisodeSpeed {
                speedMenu
            } else {
                // Like / unlike the now-playing track (one-shot; local toggle state).
                iconButton(app.isCurrentLiked ? "heart.fill" : "heart",
                           tint: app.isCurrentLiked ? DZ.accent : DZ.textSec) {
                    app.toggleLikeCurrent()
                }
                .disabled(app.current == nil || app.playingEpisode)
                .help(app.isCurrentLiked ? L("Unlike") : L("Like"))
                .accessibilityLabel(L("Like"))
                .accessibilityValue(app.isCurrentLiked ? L("On") : L("Off"))
            }
            panelButton("quote.bubble", L("Lyrics"), .lyrics)
                .disabled(app.current == nil && app.panel != .lyrics)
            if all {
                // Jump to the now-playing track's artist.
                iconButton("music.mic", tint: DZ.textSec) {
                    app.openArtistForCurrent()
                }
                .disabled(app.current?.artists.first == nil)
                .help(L("Go to Artist"))
                .accessibilityLabel(L("Go to Artist"))
                // OpenDeezer Connect: pick a device to play on (Spotify-Connect style).
                iconButton("rectangle.connected.to.line.below",
                           tint: app.isConnectedRemote ? DZ.accent : DZ.textSec) {
                    app.showDevicePicker = true
                    app.discoverDevices()
                }
                .help(app.isConnectedRemote ? L("Connected — choose a device") : L("Connect to a device"))
                .accessibilityLabel(app.isConnectedRemote ? L("Connected — choose a device")
                                                          : L("Connect to a device"))
            }
            panelButton("list.bullet", L("Up Next"), .queue)
            if all {
                HStack(spacing: 6) {
                    Image(systemName: "speaker.fill").font(.system(size: 11)).foregroundStyle(DZ.textSec)
                        .accessibilityHidden(true)
                    Slider(value: Binding(get: { app.volume }, set: { app.setVolume($0) }), in: 0...1)
                        .frame(width: 84).tint(DZ.fill)
                        .accessibilityLabel(L("Volume"))
                        .accessibilityValue(app.volume.formatted(.percent.precision(.fractionLength(0))))
                }
            }
        }
        .fixedSize()
    }

    /// Where the heart is for a song: an episode can't be liked, but it has a speed.
    private var speedMenu: some View {
        Menu {
            EpisodeSpeedPicker().pickerStyle(.inline).labelsHidden()
        } label: {
            Text(AppState.speedText(app.episodeSpeed))
                .font(.system(size: 12, weight: .semibold)).monospacedDigit()
                .foregroundStyle(app.episodeSpeed == 1 ? DZ.textSec : DZ.accent)
        }
        .menuStyle(.button).buttonStyle(.plain).menuIndicator(.hidden)
        .fixedSize()
        .help(L("Playback speed"))
        .accessibilityLabel(L("Playback speed"))
        .accessibilityValue(AppState.speedText(app.episodeSpeed))
    }

    /// Opens a panel beside the page, or closes it.
    private func panelButton(_ symbol: String, _ name: String, _ panel: SidePanel) -> some View {
        let open = app.showing(panel)
        return iconButton(symbol, tint: open.wrappedValue ? DZ.accent : DZ.textSec) {
            open.wrappedValue.toggle()
        }
        .help(name)
        .accessibilityLabel(name)
        .accessibilityValue(open.wrappedValue ? L("On") : L("Off"))
    }

    private func iconButton(_ symbol: String, size: CGFloat = 15,
                            tint: Color, _ action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Image(systemName: symbol).font(.system(size: size)).foregroundStyle(tint)
        }
        .buttonStyle(.plain)
    }
}

/// The speeds an episode can be played at, for the player bar and the Playback menu.
struct EpisodeSpeedPicker: View {
    @EnvironmentObject var app: AppState

    var body: some View {
        Picker(L("Playback speed"),
               selection: Binding(get: { app.episodeSpeed }, set: { app.setEpisodeSpeed($0) })) {
            ForEach(AppState.episodeSpeeds, id: \.self) { Text(AppState.speedText($0)).tag($0) }
        }
    }
}

private struct Scrubber: View {
    @EnvironmentObject var app: AppState
    @ObservedObject var clock: PlaybackClock
    @State private var scrubbing = false
    @State private var scrub = 0.0

    private var progress: Double {
        app.durationMs > 0 ? min(1, Double(clock.positionMs) / Double(app.durationMs)) : 0
    }

    var body: some View {
        HStack(spacing: 6) {
            Text(Track.timeText(scrubbing ? Int64(scrub * Double(app.durationMs)) : clock.positionMs))
                .font(.system(size: 11)).monospacedDigit().foregroundStyle(DZ.textSec)
            Slider(value: Binding(
                get: { scrubbing ? scrub : progress },
                set: { scrub = $0 }),
                in: 0...1,
                onEditingChanged: { editing in
                    scrubbing = editing
                    if !editing { app.seek(toFraction: scrub) }
                })
            .controlSize(.mini)
            .tint(DZ.fill)
            .accessibilityLabel(L("Playback position"))
            .accessibilityValue(Lf("%@ of %@", Track.timeText(clock.positionMs),
                                   Track.timeText(app.durationMs)))
            .disabled(app.current == nil)
            Text(Track.timeText(app.durationMs))
                .font(.system(size: 11)).monospacedDigit().foregroundStyle(DZ.textSec)
        }
        .environment(\.layoutDirection, .leftToRight) // time runs left to right in every language
    }
}
