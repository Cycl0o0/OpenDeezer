import SwiftUI

/// Top-level state machine: launch spinner -> login -> app.
struct RootView: View {
    @StateObject private var session = SessionStore.shared
    @StateObject private var player = PlayerController.shared
    @StateObject private var library = LibraryStore.shared
    @StateObject private var updates = UpdateStore.shared
    @StateObject private var downloads = DownloadStore.shared
    @ObservedObject private var navigation = Navigation.shared

    var body: some View {
        Group {
            switch session.phase {
            case .launching:
                LaunchView()
                    .task { await session.bootstrap() }
            case .loggedOut:
                LoginView()
            case .noInternet:
                NoInternetView()
            case .ready:
                MainTabView().id(session.profileGeneration)
            }
        }
        .environmentObject(session)
        .environmentObject(player)
        .environmentObject(library)
        .environmentObject(updates)
        .environmentObject(downloads)
        .tint(Palette.accent)
        .motion(.easeInOut, value: session.phase)
        .modifier(QueueEndedAlert(isOnTop: !navigation.showNowPlaying && !downloads.isAsking))
        .alert("Profile not saved",
               isPresented: Binding(
                 get: { session.unsavedProfileID != nil },
                 set: { if !$0 { session.dismissUnsavedProfileWarning() } }
               ),
               presenting: session.unsavedProfileID) { id in
            Button("Retry") { Task { await session.retrySaveListener(id) } }
            Button("Done", role: .cancel) {}
        } message: { _ in
            Text("You're now on this profile, but OpenDeezer couldn't save the choice. The next launch will open your previous profile.")
        }
    }
}

/// The question at the end of the queue, and why a connected player refused a song.
/// Asked by a page under a sheet it closes the sheet, so the player and what opens
/// over it ask it too: only the one that `isOnTop` does.
struct QueueEndedAlert: ViewModifier {
    @ObservedObject private var player = PlayerController.shared
    var isOnTop = true

    func body(content: Content) -> some View {
        content.alert(title,
                      isPresented: Binding(
                        get: { isOnTop && player.autoplayPrompt != nil },
                        set: { if !$0 { player.declineAutoplay() } }
                      )) {
            if player.autoplayPrompt == .offer {
                Button("Play") { player.acceptAutoplay() }
                Button("Not now", role: .cancel) { player.declineAutoplay() }
            } else {
                Button("Done", role: .cancel) { player.autoplayPrompt = nil }
            }
        } message: {
            if player.autoplayPrompt == .offer {
                Text("Play similar tracks?")
            } else if player.autoplayPrompt == .ownSongs {
                Text("Over Tailscale you control what a player is playing. Choose the songs on the player itself.")
            }
        }
    }

    private var title: String {
        switch player.autoplayPrompt {
        case .missing: return String(localized: "Couldn't find similar tracks")
        case .ownSongs: return String(localized: "This player chooses its own songs")
        default: return String(localized: "The queue ended")
        }
    }
}

/// Same background as the first real screen, so launching doesn't flash.
private struct LaunchView: View {
    var body: some View {
        VStack(spacing: 16) {
            Image(systemName: "music.note")
                .font(.largeTitle.weight(.semibold))
                .foregroundStyle(Palette.accent)
                .accessibilityHidden(true)
            ProgressView()
                .accessibilityLabel("Loading")
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(Color(.systemBackground))
    }
}
