import SwiftUI

// A context menu can remain open while the same playlist is loaded again.
// Each successful browse owns a distinct source, even for identical tracks.
final class PlaylistOrder {
    let id = UUID()
    let owner: String
    let playlist: String
    let rows: [Track]
    let repeated: Bool

    init?(owner: String, playlist: String, rows: [Track]) {
        guard !owner.isEmpty, !playlist.isEmpty, (2...40).contains(rows.count),
              rows.allSatisfy({ row in UInt64(row.id).map { $0 > 0 && String($0) == row.id } == true }) else { return nil }
        self.owner = owner
        self.playlist = playlist
        self.rows = rows
        repeated = Set(rows.map(\.id)).count != rows.count
    }
}

// Dismissal and the worker race for one approval. A lost answer never
// reactivates the original Save button.
final class PlaylistMove: Identifiable, @unchecked Sendable {
    let id = UUID()
    let order: PlaylistOrder
    let page: ListPage
    let from: Int
    private let lock = NSLock()
    private var available = true

    init?(order: PlaylistOrder, page: ListPage, from: Int) {
        guard !order.repeated, order.rows.indices.contains(from) else { return nil }
        self.order = order
        self.page = page
        self.from = from
    }

    func close() {
        lock.lock()
        available = false
        lock.unlock()
    }

    func claim(_ to: Int) -> PlaylistForm.Request? {
        lock.lock()
        defer { lock.unlock() }
        guard available, order.rows.indices.contains(to), to != from else { return nil }
        available = false
        return PlaylistForm.Request(action: "move", id: order.playlist,
                                    tracks: order.rows.map(\.id), from: from, to: to)
    }

    func preview(_ to: Int) -> [Track] {
        var rows = order.rows
        guard rows.indices.contains(to) else { return rows }
        let song = rows.remove(at: from)
        rows.insert(song, at: to)
        return rows
    }
}

struct PlaylistMoveSheet: View {
    @EnvironmentObject private var app: AppState
    let move: PlaylistMove
    @State private var destination: Int
    @State private var saving = false

    init(move: PlaylistMove) {
        self.move = move
        _destination = State(initialValue: move.from)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text(L("Move song")).font(.title2.bold())
            let song = move.order.rows[move.from]
            Text(song.name + " · " + song.artistLine).lineLimit(2)
            Picker(L("New position"), selection: $destination) {
                ForEach(move.order.rows.indices, id: \.self) { i in
                    Text(String(i + 1)).tag(i)
                }
            }.disabled(saving)
            ScrollViewReader { reader in
                List(Array(move.preview(destination).enumerated()), id: \.offset) { index, track in
                    HStack {
                        Text(String(index + 1)).monospacedDigit().foregroundStyle(.secondary)
                            .frame(width: 26, alignment: .trailing)
                        Text(track.name).lineLimit(1)
                        Spacer()
                        Text(track.artistLine).lineLimit(1).foregroundStyle(.secondary)
                    }
                    .fontWeight(index == destination ? .bold : .regular)
                    .listRowBackground(index == destination ? Color.accentColor.opacity(0.15) : Color.clear)
                    .accessibilityAddTraits(index == destination ? .isSelected : [])
                }
                .frame(height: 228)
                .onAppear { reader.scrollTo(destination, anchor: .center) }
                .onChange(of: destination) { _, _ in reader.scrollTo(destination, anchor: .center) }
            }
            HStack {
                if saving { ProgressView().controlSize(.small) }
                Spacer()
                Button(L("Cancel"), role: .cancel) { app.cancelMove(move) }
                    .keyboardShortcut(.cancelAction).disabled(saving)
                Button(saving ? L("Saving…") : L("Save")) {
                    guard !saving else { return }
                    saving = true
                    let target = destination
                    Task { await app.saveMove(move, to: target) }
                }
                .keyboardShortcut(.defaultAction)
                .disabled(saving || destination == move.from)
            }
        }
        .padding(24)
        .frame(width: 462)
        .interactiveDismissDisabled(saving)
    }
}
