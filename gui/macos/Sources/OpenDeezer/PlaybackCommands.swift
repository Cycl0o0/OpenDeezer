import SwiftUI
import AppKit

// The Playback menu: every player command, on the keys Apple's Music app uses.
struct PlaybackCommands: Commands {
    @ObservedObject var app: AppState

    var body: some Commands {
        CommandMenu(L("Playback")) { PlaybackMenu().environmentObject(app) }
    }
}

struct PlaybackMenu: View {
    @EnvironmentObject var app: AppState

    private var playing: Bool { app.current != nil }
    private var song: Bool { playing && !app.playingEpisode }

    var body: some View {
        Button(app.state == .playing ? L("Pause") : L("Play")) { app.togglePause() }
            .keyboardShortcut(.space, modifiers: [])
            .disabled(!playing)
        Button(L("Next")) { app.next() }
            .arrowShortcut(.rightArrow)
            .disabled(app.queueTracks.isEmpty && !app.deviceHasOwnMusic)
        Button(L("Previous")) { app.prev() }
            .arrowShortcut(.leftArrow)
            .disabled(app.queueTracks.isEmpty && !app.deviceHasOwnMusic)
        Button(L("Forward 10 Seconds")) { app.seek(byMs: 10_000) }
            .arrowShortcut(.rightArrow, [.command, .option])
            .disabled(!playing)
        Button(L("Back 10 Seconds")) { app.seek(byMs: -10_000) }
            .arrowShortcut(.leftArrow, [.command, .option])
            .disabled(!playing)

        Divider()
        Toggle(L("Shuffle"), isOn: Binding(get: { app.shuffle }, set: { app.setShuffle($0) }))
        Picker(L("Repeat"), selection: Binding(get: { app.repeatMode }, set: { app.setRepeat($0) })) {
            Text(L("Off")).tag(RepeatMode.off)
            Text(L("All")).tag(RepeatMode.all)
            Text(L("One")).tag(RepeatMode.one)
        }
        EpisodeSpeedPicker().disabled(!app.hasEpisodeSpeed)

        Divider()
        Button(L("Increase Volume")) { app.changeVolume(by: 0.05) }
            .arrowShortcut(.upArrow)
            .disabled(app.volume >= 1)
        Button(L("Decrease Volume")) { app.changeVolume(by: -0.05) }
            .arrowShortcut(.downArrow)
            .disabled(app.volume <= 0)
        Toggle(L("Mute"), isOn: Binding(get: { app.volume <= 0 }, set: { app.setMuted($0) }))
            .arrowShortcut(.downArrow, [.command, .option])

        Divider()
        Button(app.isCurrentLiked ? L("Unlike") : L("Like")) { app.toggleLikeCurrent() }
            .keyboardShortcut("l", modifiers: [.command, .shift])
            .disabled(!song)
        Toggle(L("Lyrics"), isOn: app.showing(.lyrics))
            .keyboardShortcut("l", modifiers: [.command, .option])
            .disabled(!song && app.panel != .lyrics)
        Button(L("Go to Artist")) { app.openArtistForCurrent() }
            .disabled(app.current?.artists.first == nil)
        Button(L("Go to Album")) { if let song = app.current { app.openAlbum(of: song) } }
            .disabled(!song)

        Divider()
        // Also reachable from the player bar's buttons.
        Toggle(L("Up Next"), isOn: app.showing(.queue))
            .keyboardShortcut("u", modifiers: [.command, .option])
            .disabled(!app.loggedIn)
        Button(L("Connect to a Device")) {
            app.showDevicePicker = true
            app.discoverDevices()
        }
        .disabled(!app.loggedIn)
    }
}

private extension View {
    /// Next points right in every language, like the player bar.
    func arrowShortcut(_ key: KeyEquivalent, _ modifiers: EventModifiers = .command) -> some View {
        keyboardShortcut(KeyboardShortcut(key, modifiers: modifiers, localization: .withoutMirroring))
    }
}

/// Two cases where the menu and the focused view both want a key and the wrong
/// one gets it: ⌘ with an arrow goes to the menu even while text is being
/// edited, and a list keeps Space for itself.
@MainActor enum PlaybackKeys {
    private static var monitor: Any?

    static func install() {
        guard monitor == nil else { return }
        monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { event in
            MainActor.assumeIsolated { handles(event) } ? nil : event
        }
    }

    private static func handles(_ event: NSEvent) -> Bool {
        guard let window = NSApp.keyWindow else { return false }
        let modifiers = event.modifierFlags.intersection([.command, .option, .control, .shift])
        if let text = window.firstResponder as? NSTextView, text.isEditable {
            guard modifiers.contains(.command), let key = event.specialKey,
                  [.leftArrow, .rightArrow, .upArrow, .downArrow].contains(key) else { return false }
            text.keyDown(with: event)
            return true
        }
        if window.firstResponder is NSTableView, modifiers.isEmpty, event.characters == " " {
            return NSApp.mainMenu?.performKeyEquivalent(with: event) ?? false
        }
        return false
    }
}

extension AppState {
    func seek(byMs delta: Int64) { seek(toMs: positionMs + delta) }

    func changeVolume(by step: Double) { setVolume(max(0, min(1, volume + step))) }

    /// Muting is a volume of zero that remembers where it came from.
    func setMuted(_ on: Bool) {
        if on {
            volumeBeforeMute = volume
            setVolume(0)
        } else {
            setVolume(volumeBeforeMute > 0 ? volumeBeforeMute : 0.5)
        }
    }

    /// Moves a queue row one place; answers where it is now.
    func moveInQueue(_ i: Int, by step: Int) -> Int {
        let to = i + step
        guard queueTracks.indices.contains(i), queueTracks.indices.contains(to) else { return i }
        moveQueue(from: [i], to: step > 0 ? to + 1 : to)
        return to
    }

    func setRepeat(_ mode: RepeatMode) {
        let raw = mode.rawValue
        Task.detached { Core.setRepeat(raw) }
    }
}
