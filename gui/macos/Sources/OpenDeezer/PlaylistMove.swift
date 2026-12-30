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
        guard !owner.isEmpty, !playlist.isEmpty, rows.count > 1,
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
    @State private var typed: String
    @State private var saving = false

    init(move: PlaylistMove) {
        self.move = move
        _destination = State(initialValue: move.from)
        _typed = State(initialValue: String(move.from + 1))
    }

    // The place somebody typed, in the digits of any keyboard.
    private func place(_ text: String) -> Int? {
        let digits = text.filter { !$0.isWhitespace }.map(\.wholeNumberValue)
        guard (1...9).contains(digits.count), !digits.contains(nil) else { return nil }
        let place = digits.reduce(0) { $0 * 10 + ($1 ?? 0) } - 1
        return move.order.rows.indices.contains(place) ? place : nil
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text(L("Move song")).font(.title2.bold())
            let song = move.order.rows[move.from]
            Text(song.name + " · " + song.artistLine).lineLimit(2)
            HStack {
                Text(L("New position")).accessibilityHidden(true)
                TextField(L("New position"), text: $typed)
                    .labelsHidden()
                    .multilineTextAlignment(.trailing)
                    .monospacedDigit()
                    .frame(width: 56)
                    .onChange(of: typed) { _, text in
                        if let place = place(text) { destination = place }
                    }
                Stepper(L("New position"), value: $destination, in: 0...(move.order.rows.count - 1))
                    .labelsHidden()
                    .accessibilityValue(String(destination + 1))
            }
            .disabled(saving)
            .onChange(of: destination) { _, to in
                if place(typed) != to { typed = String(to + 1) }
            }
            ScrollViewReader { reader in
                List(Array(move.preview(destination).enumerated()), id: \.offset) { index, track in
                    HStack {
                        Text(String(index + 1)).monospacedDigit().foregroundStyle(.secondary)
                            .frame(minWidth: 26, alignment: .trailing)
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
                .disabled(saving || destination == move.from || place(typed) != destination)
            }
        }
        .padding(24)
        .frame(width: 462)
        .interactiveDismissDisabled(saving)
    }
}
