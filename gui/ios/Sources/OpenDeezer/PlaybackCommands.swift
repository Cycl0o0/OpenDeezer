import Combine
import SwiftUI

/// The commands of a hardware keyboard, on the keys of Apple's Music app.
/// iPadOS lists them in the menu bar and while ⌘ is held. Those that switch
/// something on and off do not repeat while their key is held.
struct PlaybackCommands: Commands {
    @StateObject private var menu = PlaybackMenu()

    private var player: PlayerController { .shared }
    private var navigation: Navigation { .shared }

    var body: some Commands {
        let now = menu.state
        CommandGroup(before: .toolbar) {
            Button("Home") { navigation.show(.home) }
                .keyboardShortcut("1")
                .disabled(!now.isReady)
            Button("Search") { navigation.search() }
                .keyboardShortcut("f")
                .disabled(!now.isReady)
            Button("Library") { navigation.show(.library) }
                .keyboardShortcut("2")
                .disabled(!now.isReady)
        }
        CommandMenu("Playback") {
            Button(now.isPlaying ? "Pause" : "Play") { player.togglePlayPause() }
                .keyboardShortcut(.space, modifiers: [])
                .buttonRepeatBehavior(.disabled)
                .disabled(!now.hasCurrent)
            Button("Next") { player.next() }
                .arrowShortcut(.rightArrow)
                .disabled(!now.canGoNext)
            Button("Previous") { player.previous() }
                .arrowShortcut(.leftArrow)
                .disabled(!now.hasCurrent)
            Button("Forward 10 Seconds") { player.seek(byMs: 10_000) }
                .arrowShortcut(.rightArrow, [.command, .option])
                .disabled(!now.hasCurrent)
            Button("Back 10 Seconds") { player.seek(byMs: -10_000) }
                .arrowShortcut(.leftArrow, [.command, .option])
                .disabled(!now.hasCurrent)

            Divider()
            Toggle("Shuffle", isOn: Binding(get: { now.isShuffle }, set: { player.setShuffle($0) }))
            Picker("Repeat", selection: Binding(get: { now.repeatMode }, set: { player.setRepeatMode($0) })) {
                ForEach(RepeatMode.allCases, id: \.self) { Text($0.accessibilityValue).tag($0) }
            }

            // Of the Connect device: the keyboard has its own keys for the iPad.
            Divider()
            Button("Increase Volume") { player.setVolume(min(1, player.volume + 0.05)) }
                .arrowShortcut(.upArrow)
                .disabled(!now.isRemote)
            Button("Decrease Volume") { player.setVolume(max(0, player.volume - 0.05)) }
                .arrowShortcut(.downArrow)
                .disabled(!now.isRemote)

            Divider()
            Button(now.isLiked ? "Unlike" : "Like") {
                if let track = player.current { LibraryStore.shared.toggleFavorite(track) }
            }
            .keyboardShortcut("l", modifiers: [.command, .shift])
            .buttonRepeatBehavior(.disabled)
            .disabled(!now.isSong)
            Button("Lyrics") { navigation.toggle(.lyrics) }
                .keyboardShortcut("l", modifiers: [.command, .option])
                .buttonRepeatBehavior(.disabled)
                .disabled(!now.isSong)
            Button("Up Next") { navigation.toggle(.queue) }
                .keyboardShortcut("u", modifiers: [.command, .option])
                .buttonRepeatBehavior(.disabled)
                .disabled(!now.hasCurrent)
            // Here because a button in Now Playing itself does not hear its shortcut.
            Button("Close") { navigation.close() }
                .keyboardShortcut(.cancelAction)
                .disabled(!now.isOpen)
        }
    }
}

/// What the menu shows. The player publishes its position several times a
/// second, and each change here rebuilds the whole menu.
@MainActor
private final class PlaybackMenu: ObservableObject {
    struct State: Equatable {
        var isReady = false, hasCurrent = false, isSong = false, isPlaying = false, isLiked = false
        var canGoNext = false, isShuffle = false, isRemote = false, isOpen = false
        var repeatMode = RepeatMode.off
    }

    @Published private(set) var state = State()

    init() {
        let player = PlayerController.shared, library = LibraryStore.shared, session = SessionStore.shared
        let navigation = Navigation.shared
        Publishers.Merge4(player.objectWillChange, library.objectWillChange, session.objectWillChange, navigation.objectWillChange)
            .receive(on: RunLoop.main) // once the change is made
            .map { _ in
                MainActor.assumeIsolated {
                    let current = player.current
                    let isSong = player.currentIsSong
                    return State(
                        isReady: session.phase == .ready, hasCurrent: current != nil, isSong: isSong,
                        isPlaying: player.isPlaying, isLiked: isSong && library.isFavorite(current?.id ?? ""),
                        canGoNext: player.canGoNext, isShuffle: player.isShuffle,
                        isRemote: !player.connectedDeviceAddr.isEmpty, isOpen: navigation.showNowPlaying,
                        repeatMode: player.repeatMode)
                }
            }
            .removeDuplicates()
            .assign(to: &$state)
    }
}

private extension View {
    /// Next points right in every language, like the player's buttons.
    func arrowShortcut(_ key: KeyEquivalent, _ modifiers: EventModifiers = .command) -> some View {
        keyboardShortcut(KeyboardShortcut(key, modifiers: modifiers, localization: .withoutMirroring))
    }
}
