import SwiftUI
import AVFoundation

@main
struct OpenDeezerApp: App {
    init() {
        // Before Init, and before the audio session: the engine log and
        // media.json have to live in a directory that survives a relaunch.
        Engine.prepareStorage()
        configureAudioSession()
    }

    @Environment(\.scenePhase) private var phase

    var body: some Scene {
        WindowGroup {
            RootView()
                .onChange(of: phase) { _, next in
                    if next == .background && PlayerController.shared.current != nil {
                        Task { await Engine.savePlayback() }
                    }
                }
        }
        .commands { PlaybackCommands() }
    }

    /// `.playback` category so audio keeps going in the background / with the
    /// screen locked, and so the Control Center / lock screen transport (wired
    /// via MPRemoteCommandCenter in PlayerController) works. Paired with
    /// `UIBackgroundModes: [audio]` in Info.plist. The session is only
    /// *activated* when playback actually starts (PlayerController) — a
    /// non-mixable session activated here would pause other apps' audio the
    /// moment the app launches.
    private func configureAudioSession() {
        let session = AVAudioSession.sharedInstance()
        do {
            try session.setCategory(.playback, mode: .default, options: [])
        } catch {
            print("AVAudioSession setup failed: \(error)")
        }
    }
}
