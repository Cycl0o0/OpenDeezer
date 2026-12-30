import SwiftUI

struct PlaylistForm: Identifiable {
    let id = UUID()
    let listener: String
    let playlistID: String?

    init(listener: String = Engine.libraryListener, playlistID: String? = nil) {
        self.listener = listener
        self.playlistID = playlistID
    }

    var isCurrent: Bool { !listener.isEmpty && listener == Engine.libraryListener }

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
        var token: String?
        var from: Int?
        var to: Int?
    }
    struct Response: Decodable {
        let status: String
        let id: String?
        let details: Details?
        let repeats: Int?
        let token: String?
        let order: [String]?
    }
}

struct PlaylistFormView: View {
    @Environment(\.dismiss) private var dismiss
    @EnvironmentObject private var library: LibraryStore
    let form: PlaylistForm
    var onSaved: (String, String) -> Void = { _, _ in }

    @State private var before: PlaylistForm.Details?
    @State private var draft = PlaylistForm.Settings()
    private enum Operation { case reading, writing }
    @State private var operation: Operation?
    private var pending: Bool { operation != nil }
    @State private var notice: LocalizedStringKey?
    @State private var canReload = false

    private var creating: Bool { form.playlistID == nil }
    private var canSave: Bool {
        !pending && notice == nil && (creating || before != nil) &&
            !draft.title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty &&
            draft != before?.settings
    }

    var body: some View {
        NavigationStack {
            Form {
                if let notice {
                    Section {
                        Text(notice)
                        if canReload {
                            Button("Reload") { Task { await load() } }.disabled(pending)
                        }
                    }
                }
                if creating || before != nil {
                    Section {
                        PlaylistSettingsFields(draft: $draft)
                    }
                    .disabled(pending || notice != nil)
                }
                if pending { ProgressView().frame(maxWidth: .infinity) }
            }
            .navigationTitle(creating ? Text("New Playlist") : Text("Edit Playlist"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button(notice != nil && !canReload ? LocalizedStringKey("Done") : "Cancel") { dismiss() }
                        .disabled(operation == .writing)
                }
                if notice == nil {
                    ToolbarItem(placement: .confirmationAction) {
                        Button(creating ? LocalizedStringKey("Create") : "Save") { save() }
                            .disabled(!canSave)
                    }
                }
            }
        }
        .interactiveDismissDisabled(operation == .writing)
        .task { if !creating && before == nil { await load() } }
    }

    @MainActor private func load() async {
        guard !pending, let id = form.playlistID else { return }
        guard form.isCurrent else { dismiss(); return }
        operation = .reading
        defer { operation = nil }
        let result = await Engine.playlistForm(form.listener, .init(action: "details", id: id))
        guard !Task.isCancelled else { return }
        guard form.isCurrent, result?.status != "listener" else { dismiss(); return }
        guard result?.status == "ok", let details = result?.details, details.id == id,
              details.ownerId == SessionStore.shared.account?.userId else {
            canReload = result?.status != "readonly"
            notice = canReload ? "Couldn’t load playlist settings." : "Only the owner can edit this playlist."
            return
        }
        before = details
        draft = details.settings
        notice = nil
        canReload = false
    }

    @MainActor private func save() {
        guard canSave else { return }
        guard form.isCurrent else { dismiss(); return }
        operation = .writing
        let request = PlaylistForm.Request(action: creating ? "create" : "update", before: before, settings: draft)
        Task {
            defer { operation = nil }
            let response = await Engine.playlistForm(form.listener, request)
            guard form.isCurrent, response?.status != "listener" else { dismiss(); return }
            switch response?.status {
            case "changed":
                notice = "This playlist changed. Reload to replace your draft with the latest settings."
                canReload = true
            case "readonly":
                notice = "Only the owner can edit this playlist."
            default:
                // A missing acknowledgement can follow a committed write. Never replay it.
                guard response?.status == "ok", let id = response?.id, !id.isEmpty,
                      creating || id == form.playlistID else {
                    await library.refreshPlaylists()
                    guard form.isCurrent else { dismiss(); return }
                    notice = "Check Playlists before trying again. Deezer didn’t confirm the change."
                    return
                }
                onSaved(id, draft.title)
                dismiss()
                await library.refreshPlaylists()
            }
        }
    }
}

struct PlaylistSettingsFields: View {
    @Binding var draft: PlaylistForm.Settings

    var body: some View {
        TextField("Playlist name", text: $draft.title)
        TextField("Description", text: $draft.description, axis: .vertical)
            .lineLimit(3...6)
        Picker("Visibility", selection: $draft.visibility) {
            Text("Private").tag(PlaylistForm.Visibility.private)
            Text("Public").tag(PlaylistForm.Visibility.public)
            Text("Collaborative").tag(PlaylistForm.Visibility.collaborative)
        }
    }
}
