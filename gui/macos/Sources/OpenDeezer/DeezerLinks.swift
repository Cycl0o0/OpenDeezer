import SwiftUI
import AppKit

/// Copy and Share for a menu that already names one Deezer item.
@ViewBuilder
func deezerLinkMenuItems(kind: String, id: String, app: AppState) -> some View {
    let url = Core.shareURL(kind: kind, id: id)
    if !url.isEmpty {
        Button {
            NSPasteboard.general.clearContents()
            NSPasteboard.general.setString(url, forType: .string)
            app.showNotice(L("Link copied"), "")
        } label: {
            Label(L("Copy link"), systemImage: "link")
        }
        ShareLink(item: url) {
            Label(L("Share"), systemImage: "square.and.arrow.up")
        }
    }
}

/// What a tile or a row offers for the page it opens.
struct LinkedPageItems: View {
    @EnvironmentObject private var app: AppState
    let kind: String
    let id: String
    let title: String
    let artwork: String

    var body: some View {
        if !kind.isEmpty && !id.isEmpty {
            if kind == "album" {
                Button { app.addAlbumToPlaylist(id: id, title: title, artwork: artwork) } label: {
                    Label(L("Add album to playlist…"), systemImage: "text.badge.plus")
                }
                Divider()
            }
            deezerLinkMenuItems(kind: kind, id: id, app: app)
        }
    }
}

/// The same two actions as buttons, for a screen that is already open.
struct DeezerLinkButtons: View {
    @EnvironmentObject private var app: AppState
    let kind: String
    let id: String

    var body: some View {
        let url = Core.shareURL(kind: kind, id: id)
        if !url.isEmpty {
            HStack(spacing: 8) {
                Button {
                    NSPasteboard.general.clearContents()
                    NSPasteboard.general.setString(url, forType: .string)
                    app.showNotice(L("Link copied"), "")
                } label: {
                    Label(L("Copy link"), systemImage: "link")
                }
                .buttonStyle(.glass)
                .help(L("Copy link"))
                ShareLink(item: url) {
                    Label(L("Share"), systemImage: "square.and.arrow.up")
                }
                .buttonStyle(.glass)
                .help(L("Share"))
            }
        }
    }
}
