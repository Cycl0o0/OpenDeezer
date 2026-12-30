import SwiftUI

/// "Up Next" bottom sheet reached from Now Playing: the live play queue with the
/// current row highlighted, tap-to-jump, swipe-to-remove, drag-to-reorder (via
/// the toolbar Edit button) and Clear. Every edit routes through
/// `PlayerController`, which owns the queue and mirrors each change into the
/// engine (so web/Connect remotes stay in sync).
struct UpNextView: View {
    /// Beside the player, whose own button closes it.
    var isPanel = false
    @EnvironmentObject private var player: PlayerController
    @EnvironmentObject private var downloads: DownloadStore
    @Environment(\.dismiss) private var dismiss

    @State private var showClearConfirm = false
    @State private var details: Track?
    @State private var playlistPicker: PlaylistAddition?

    var body: some View {
        NavigationStack {
            Group {
                if isEmpty {
                    ContentUnavailableMessage(
                        systemImage: "music.note.list", title: "Queue is empty",
                        message: String(localized: "Songs you play will line up here.")
                    )
                } else {
                    queueList
                }
            }
            .navigationTitle("Up Next")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                if !isPanel {
                    ToolbarItem(placement: .topBarLeading) {
                        Button { dismiss() } label: { Image(systemName: "chevron.down").font(.headline) }
                            .accessibilityLabel("Done")
                    }
                }
                ToolbarItem(placement: .topBarTrailing) {
                    if !isEmpty { EditButton() }
                }
                ToolbarItemGroup(placement: .bottomBar) {
                    if !isEmpty {
                        Button {
                            // Include earlier rows and the current song, in the order shown at the tap.
                            let ids = player.queue.map(\.id)
                            guard !ids.isEmpty else { return }
                            playlistPicker = PlaylistAddition(source: .queue(ids),
                                                               title: String(localized: "\(ids.count) songs"))
                        } label: {
                            Text("Save Queue")
                        }
                        Spacer()
                        Button(role: .destructive) { showClearConfirm = true } label: {
                            Label("Clear", systemImage: "trash")
                        }
                        .tint(.red)
                    }
                }
            }
            .sheet(item: $playlistPicker) { AddToPlaylistSheet(picker: $0) }
            .confirmationDialog("Clear the queue?", isPresented: $showClearConfirm, titleVisibility: .visible) {
                Button("Clear Queue", role: .destructive) { player.clearQueue() }
                Button("Cancel", role: .cancel) {}
            } message: {
                Text("This keeps the current song playing and removes the rest.")
            }
        }
    }

    private var isEmpty: Bool { player.queue.isEmpty || player.deviceHasOwnMusic }

    private var queueList: some View {
        List {
            ForEach(Array(player.queueOccurrences.enumerated()), id: \.element) { index, _ in
                if player.queue.indices.contains(index) {
                    row(index: index, track: player.queue[index])
                        .deleteDisabled(player.isCurrentQueueRow(index))
                }
            }
            .onMove { source, destination in
                player.moveInQueue(fromOffsets: source, toOffset: destination)
            }
            .onDelete { offsets in
                player.removeFromQueue(atOffsets: offsets)
            }
        }
        .listStyle(.plain)
        .sheet(item: $details) { SongDetailsSheet(track: $0) }
    }

    @ViewBuilder private func row(index: Int, track: Track) -> some View {
        let isCurrent = player.isCurrentQueueRow(index)
        Button {
            guard !isCurrent else { return }
            player.jumpToQueueIndex(index)
        } label: {
            HStack(spacing: 12) {
                RemoteArtwork(url: track.artworkUrl, cornerRadius: 6)
                    .frame(width: 46, height: 46)
                    .overlay {
                        if isCurrent {
                            ZStack {
                                Color.black.opacity(0.35)
                                Image(systemName: player.isPlaying ? "speaker.wave.2.fill" : "pause.fill")
                                    .font(.caption)
                                    .foregroundStyle(.white)
                            }
                            .clipShape(RoundedRectangle(cornerRadius: 6))
                        }
                    }
                VStack(alignment: .leading, spacing: 2) {
                    HStack(spacing: 6) {
                        Text(track.name)
                            .font(.body)
                            .lineLimit(1)
                            .foregroundStyle(isCurrent ? Palette.accent : .primary)
                        if track.explicit { ExplicitBadge() }
                    }
                    Text(track.artistLine)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }
                Spacer()
                if downloads.isOffline(track.id) {
                    Image(systemName: "arrow.down.circle.fill")
                        .font(.caption)
                        .foregroundStyle(Palette.accent)
                        .accessibilityLabel("Downloaded")
                }
                Text(track.durationText)
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .contextMenu { SongPlaceItems(track: track, details: $details) }
        .accessibilityElement(children: .combine)
        .accessibilityLabel(isCurrent
            ? String(localized: "Now playing, \(track.name), \(track.artistLine)")
            : String(localized: "\(track.name), \(track.artistLine)"))
        .accessibilityHint(isCurrent ? "" : String(localized: "Double tap to play"))
    }
}
