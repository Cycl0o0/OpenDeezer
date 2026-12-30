import SwiftUI

/// Compact now-playing bar. In `accessory` mode it renders inside the iOS 26
/// `tabViewBottomAccessory` (the system supplies the Liquid-Glass container that
/// docks above the tab bar); otherwise it draws its own glass pill for the
/// pre-iOS-26 `safeAreaInset` fallback. Tapping it (handled by the parent) opens
/// the full Now Playing sheet; with no `onOpen` (the No-Internet screen) the
/// track info is plain text and only the transport buttons act.
struct MiniPlayerView: View {
    @EnvironmentObject private var player: PlayerController
    var accessory = false
    let onOpen: (() -> Void)?

    var body: some View {
        if accessory {
            row
                .padding(.horizontal, 12)
                .frame(maxWidth: .infinity)
                .contentShape(Rectangle())
        } else {
            row
                .padding(.leading, 8)
                .padding(.trailing, 10)
                .padding(.vertical, 6)
                .frame(minHeight: Palette.miniPlayerHeight)
                .glassPill()
                .overlay(alignment: .bottom) { progressBar }
        }
    }

    private var row: some View {
        HStack(spacing: 12) {
            if let onOpen {
                Button(action: onOpen) { trackInfo }
                    .buttonStyle(.plain)
                    .accessibilityLabel("Now Playing")
                    .accessibilityValue(nowPlayingAccessibilityValue)
            } else {
                trackInfo
                    .accessibilityElement(children: .ignore)
                    .accessibilityLabel("Now Playing")
                    .accessibilityValue(nowPlayingAccessibilityValue)
            }

            Button {
                player.togglePlayPause()
            } label: {
                Group {
                    if player.state == .loading {
                        ProgressView()
                    } else {
                        Image(systemName: player.isPlaying ? "pause.fill" : "play.fill")
                            .font(.title3)
                    }
                }
                .frame(width: 44, height: 44)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .disabled(player.state == .loading)
            .accessibilityLabel(playPauseAccessibilityLabel)

            Button {
                if player.current?.isEpisode == true { player.skipEpisode(30) } else { player.next() }
            } label: {
                Image(systemName: player.current?.isEpisode == true ? "goforward.30" : "forward.fill")
                    .font(.body)
                    .frame(width: 44, height: 44)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .disabled(player.current?.isEpisode == true ? !player.canSkipEpisode : !player.canGoNext)
            .accessibilityLabel(player.current?.isEpisode == true ? Text("Forward 30 seconds") : Text("Next"))
        }
    }

    private var trackInfo: some View {
        HStack(spacing: 12) {
            RemoteArtwork(url: player.current?.artworkUrl ?? "", cornerRadius: 8)
                .frame(width: 40, height: 40)

            VStack(alignment: .leading, spacing: 1) {
                Text(player.current?.name ?? "")
                    .font(.subheadline.weight(.semibold))
                    .lineLimit(1)
                Text(player.state == .errored
                     ? String(localized: "Couldn't play this track")
                     : (player.current?.artistLine ?? ""))
                    .font(.caption)
                    .foregroundStyle(player.state == .errored ? Color.red : Color.secondary)
                    .lineLimit(1)
            }
        }
        .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
        .contentShape(Rectangle())
    }

    private var progressBar: some View {
        GeometryReader { geo in
            Capsule()
                .fill(Palette.accent)
                .frame(width: geo.size.width * progressFraction, height: 2)
        }
        .frame(height: 2)
        .padding(.horizontal, 14)
        .padding(.bottom, 3)
    }

    private var progressFraction: CGFloat {
        guard player.durationMs > 0 else { return 0 }
        return CGFloat(min(max(Double(player.positionMs) / Double(player.durationMs), 0), 1))
    }

    private var nowPlayingAccessibilityValue: String {
        [player.current?.name, player.current?.artistLine]
            .compactMap { $0 }
            .filter { !$0.isEmpty }
            .joined(separator: ", ")
    }

    private var playPauseAccessibilityLabel: String {
        if player.state == .loading { return String(localized: "Loading") }
        if player.state == .errored { return String(localized: "Retry") }
        return player.isPlaying ? String(localized: "Pause") : String(localized: "Play")
    }
}
