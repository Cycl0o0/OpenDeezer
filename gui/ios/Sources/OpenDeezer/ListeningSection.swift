import SwiftUI

struct ListeningSection: View {
    @ObservedObject var model: ListeningSettings
    @Environment(\.openURL) private var openURL
    @Environment(\.scenePhase) private var scene

    var body: some View {
        let displayed = model.revision
        let name = model.account
        let step = model.step
        Section("Listening privacy") {
            sharingToggle(0, displayed: displayed) {
                Text("Private listening")
                Text("Pauses Last.fm and ListenBrainz. Local history stays on.")
                    .font(.caption).foregroundStyle(.secondary)
            }

            // A provider that is not set up has no switch.
            if model.options[1] >= 0 {
                sharingToggle(1, displayed: displayed) {
                    Text(verbatim: "Last.fm")
                    if !name.isEmpty {
                        Text(verbatim: name).font(.caption).foregroundStyle(.secondary).privacySensitive()
                    }
                }
            }
            if step != .idle {
                lastFM(step, name: name, displayed: displayed)
            } else if !name.isEmpty {
                Button("Disconnect Last.fm", role: .destructive) { model.start(from: displayed) }
            } else if model.options[1] < 0 && model.options[0] == 0 {
                Button("Connect Last.fm") { model.start(from: displayed) }
            }

            if model.options[2] >= 0 {
                sharingToggle(2, displayed: displayed) { Text(verbatim: "ListenBrainz") }
            } else if step == .idle && model.options[0] == 0 {
                SecureField("ListenBrainz user token", text: Binding(
                    get: { model.token }, set: { model.edit(.token, $0, from: displayed) }
                ))
                .accessibilityLabel("ListenBrainz user token")
                .privacySensitive()
                Button("Connect ListenBrainz") { model.connectListenBrainz(from: displayed) }
                    .disabled(model.token.isEmpty)
            }

            if let message = model.message {
                Text(message).font(.footnote).foregroundStyle(.secondary)
            }
        }
        // Entering the browser must leave the approval handle intact.
        .onChange(of: scene) { _, phase in
            if phase == .background {
                model.clearInputs()
            }
        }
    }

    /// Private listening (0) pauses the other two. A switch shows what the engine kept.
    private func sharingToggle<Name: View>(_ key: Int, displayed: UUID, @ViewBuilder name: () -> Name) -> some View {
        Toggle(isOn: Binding(
            get: { model.options[key] == 1 },
            set: { model.toggle(key, $0, from: displayed) }
        )) {
            VStack(alignment: .leading, spacing: 2, content: name)
        }
        .tint(Palette.fill)
        .disabled(model.options[key] < 0 || (key != 0 && (model.options[0] != 0 || model.step != .idle)))
    }

    @ViewBuilder
    private func lastFM(_ step: ListeningSettings.Step, name: String, displayed: UUID) -> some View {
        switch step {
        case .credentials:
            Text("Use your own Last.fm API account. Approval shares song titles and artists for this profile and saves the API key, shared secret and session on this device. Enter your password only on Last.fm.")
                .font(.footnote).foregroundStyle(.secondary)
            Link("Create an API account", destination: URL(string: "https://www.last.fm/api/account/create")!)
            Group {
                SecureField("API key", text: Binding(
                    get: { model.key }, set: { model.edit(.key, $0, from: displayed) }
                ))
                .accessibilityLabel("API key")
                SecureField("Shared secret", text: Binding(
                    get: { model.secret }, set: { model.edit(.secret, $0, from: displayed) }
                ))
                .accessibilityLabel("Shared secret")
            }
            .autocorrectionDisabled()
            .textInputAutocapitalization(.never)
            .keyboardType(.asciiCapable)
            .privacySensitive()
            Button("Request approval link") { model.request(from: displayed) }
                .disabled(model.key.isEmpty || model.secret.isEmpty)
        case .link, .waiting:
            Text("Check which Last.fm account is signed in, allow access in the browser, then return here to check approval.")
                .font(.footnote).foregroundStyle(.secondary)
            Button("Open Last.fm") {
                model.visit(from: displayed) { page, reply in
                    openURL(page) { accepted in reply(accepted) }
                }
            }
            if step == .waiting {
                Button("Check approval") { model.confirm(from: displayed) }
            }
        case .retrySave:
            Button("Retry") { model.confirm(from: displayed) }
        case .confirmRemoval:
            Text("Disconnect \(name) from Last.fm on this device? This deletes the saved credentials and unsent listens. Revoke access on Last.fm to end the grant there too.")
                .privacySensitive()
            Button("Disconnect Last.fm", role: .destructive) { model.disconnect(name, from: displayed) }
        case .requesting, .opening, .checking, .removing:
            ProgressView().frame(maxWidth: .infinity)
        case .idle:
            EmptyView()
        }
        // Disconnect may already have erased local data. Never imply that it
        // can be undone after the destructive confirmation has been accepted.
        if step != .removing {
            Button("Cancel", role: .cancel) { model.cancel(displayed) }
        }
    }
}
