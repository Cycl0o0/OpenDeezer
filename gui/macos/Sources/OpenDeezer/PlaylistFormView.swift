import SwiftUI

struct PlaylistForm: Identifiable {
    let id = UUID()
    let listener: String
    let playlistID: String?

    enum Visibility: String, Codable {
        case `private`, `public`, collaborative
    }
    struct Settings: Codable, Equatable {
        var title = ""
        var description = ""
        var visibility: Visibility = .private
    }
    struct Details: Codable {
        let id: String
        let ownerId: String
        let settings: Settings
    }
    struct Request: Encodable {
        let action: String
        var id: String?
        var before: Details?
        var settings: Settings?
        var tracks: [String]?
        var album: String?
        var from: Int?
        var to: Int?
        var token: String?
    }
    struct Response: Decodable {
        let status: String
        let repeats: Int?
        let token: String?
        let id: String?
        let details: Details?
        var order: [String]?
    }
}

struct PlaylistFields: View {
    @Binding var settings: PlaylistForm.Settings

    var body: some View {
        Form {
            TextField(L("Playlist name"), text: $settings.title)
            TextField(L("Description"), text: $settings.description, axis: .vertical)
                .lineLimit(3...6)
            Picker(L("Visibility"), selection: $settings.visibility) {
                Text(L("Private")).tag(PlaylistForm.Visibility.private)
                Text(L("Public")).tag(PlaylistForm.Visibility.public)
                Text(L("Collaborative")).tag(PlaylistForm.Visibility.collaborative)
            }
        }
    }
}

struct PlaylistFormView: View {
    @EnvironmentObject private var app: AppState
    let form: PlaylistForm
    @State private var original: PlaylistForm.Details?
    @State private var draft = PlaylistForm.Settings()
    @State private var saving = false
    @State private var loading = false
    @State private var errorText: String?
    @State private var canReload = false

    private var creating: Bool { form.playlistID == nil }
    private var pending: Bool { loading || saving }

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            Text(creating ? L("New Playlist") : L("Edit Playlist")).font(.title2.bold())
            if creating || original != nil {
                PlaylistFields(settings: $draft)
                .disabled(pending || errorText != nil)
            }
            if let errorText {
                Text(errorText).fixedSize(horizontal: false, vertical: true)
            }
            HStack {
                if pending { ProgressView().controlSize(.small) }
                Spacer()
                Button(L("Cancel"), role: .cancel) { app.playlistForm = nil }
                    .keyboardShortcut(.cancelAction).disabled(saving)
                if canReload {
                    Button(L("Reload")) { Task { await load() } }.disabled(pending)
                } else if errorText == nil && (creating || original != nil) {
                    Button(creating ? L("Create") : L("Save")) { save() }
                        .keyboardShortcut(.defaultAction)
                        .disabled(pending || draft.title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ||
                                  draft == original?.settings)
                }
            }
        }
        .padding(24)
        .frame(width: 460)
        .interactiveDismissDisabled(saving)
        .task { if !creating { await load() } }
    }

    @MainActor private func load() async {
        guard let id = form.playlistID, !pending, app.playlistForm?.id == form.id else { return }
        loading = true
        let key = form.listener
        let response = await Task.detached {
            Core.playlistForm(key, .init(action: "details", id: id))
        }.value
        guard app.playlistForm?.id == form.id else { return }
        loading = false
        if response?.status == "listener" {
            app.playlistForm = nil
            return
        }
        guard response?.status == "ok", let details = response?.details,
              details.id == id, details.ownerId == app.userID else {
            canReload = response?.status != "readonly"
            errorText = canReload ? L("Couldn’t load playlist settings.") : L("Only the owner can edit this playlist.")
            return
        }
        original = details
        draft = details.settings
        errorText = nil
        canReload = false
    }

    @MainActor private func save() {
        guard !pending, errorText == nil, app.playlistForm?.id == form.id,
              creating || original?.id == form.playlistID else { return }
        saving = true
        let key = form.listener
        let request = PlaylistForm.Request(action: creating ? "create" : "update", before: original, settings: draft)
        Task {
            let response = await Task.detached { Core.playlistForm(key, request) }.value
            guard app.playlistForm?.id == form.id else { return }
            saving = false
            switch response?.status {
            case "listener":
                app.playlistForm = nil
            case "changed":
                errorText = L("This playlist changed. Reload to replace your draft with the latest settings.")
                canReload = true
            case "readonly":
                errorText = L("Only the owner can edit this playlist.")
            default:
                app.finishPlaylistForm(form)
                if response?.status != "ok" || (response?.id ?? "").isEmpty {
                    app.showNotice(L("Playlists"), L("Check Playlists before trying again. Deezer didn’t confirm the change."))
                }
            }
        }
    }
}
