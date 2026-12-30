import SwiftUI
import UIKit

/// The public Deezer page for an item the screen already has. An empty
/// result means this kind or id cannot be shared.
enum DeezerLinks {
    static func page(kind: String, id: String) -> String {
        let kind = kind.trimmingCharacters(in: .whitespacesAndNewlines)
        let id = id.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !kind.isEmpty, !id.isEmpty else { return "" }
        return Engine.shareURL(kind: kind, id: id)
    }

    static func copy(_ url: String) {
        guard !url.isEmpty else { return }
        UIPasteboard.general.string = url
    }

    /// Opens or plays what a link names. False when this app cannot. Does nothing
    /// once the task that asked is cancelled.
    @MainActor static func open(_ raw: String) async -> Bool {
        guard let link = await Engine.resolveLink(raw), !Task.isCancelled else { return false }
        // A link has only the id. A song's name is asked for here, the pages find theirs.
        switch link.kind {
        case "track":
            let track = await Engine.track(link.id) ?? Track(id: link.id, name: "", durationMs: 0)
            if !Task.isCancelled { PlayerController.shared.play(track) }
        case "episode":
            PlayerController.shared.playEpisode(Episode(
                id: link.id, title: "", description: "", artworkUrl: "",
                durationMs: 0, releaseDate: "", podcastName: ""
            ))
        case "album": Navigation.shared.open(.album(Album(id: link.id, name: "")))
        case "playlist":
            let known = LibraryStore.shared.playlists.first { $0.id == link.id }
            Navigation.shared.open(.playlist(known ?? Playlist(
                id: link.id, name: "", owner: "", ownerId: nil, canEdit: nil, trackCount: 0, artworkUrl: "")))
        case "artist": Navigation.shared.open(.artist(id: link.id, name: ""))
        case "show":
            Navigation.shared.open(.podcast(Podcast(
                id: link.id, name: "", description: "", artworkUrl: "", episodeCount: 0)))
        default: return false
        }
        return true
    }

    /// Copy and Share for a menu that already names one Deezer item.
    @ViewBuilder
    static func menuItems(kind: String, id: String, copied: Binding<Bool>) -> some View {
        if !page(kind: kind, id: id).isEmpty {
            Button {
                copy(page(kind: kind, id: id))
                copied.wrappedValue = true
            } label: {
                Label("Copy link", systemImage: "link")
            }
            ShareLink(item: page(kind: kind, id: id)) {
                Label("Share", systemImage: "square.and.arrow.up")
            }
        }
    }
}

extension View {
    func linkCopiedAlert(_ isPresented: Binding<Bool>) -> some View {
        alert("Link copied", isPresented: isPresented) {
            Button("Done", role: .cancel) {}
        }
    }
}
