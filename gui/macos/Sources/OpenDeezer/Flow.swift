import SwiftUI

struct FlowRequest: Encodable {
    let action: String
    var handle: String?
    var version: Int64?
    var index: Int?
    var tuner: String?
    var track: String?
    var confirmed: Bool?
}

struct FlowReply: Decodable {
    let status: String
    let handle: String?
    let version: Int64?
    let tracks: [Track]?
    let tuners: [FlowChoice]?
    let settings: FlowSettings?
}

struct FlowChoice: Decodable, Identifiable {
    let id, title: String
}

struct FlowSettings: Decodable {
    struct Group: Decodable {
        let ID, Title: String
        let Enabled, Edited: Bool
    }
    let Customizable: Bool
    let Considered, Excluded: [Group]?

    var canReset: Bool {
        Customizable && ((Considered ?? []) + (Excluded ?? [])).contains(where: \.Edited)
    }
}

// One handle for the visible selection, another for the queue that owns playback.
// The engine generates a new handle even when the listener picks the same mix.
struct FlowPage: Identifiable {
    let id, listener: String
    var choices: [FlowChoice] = []
    var version: Int64?

    func request(_ command: FlowRequest) async -> FlowReply? {
        var request = command
        request.handle = id
        let body = request
        return await Task.detached { Core.flowRequest(listener, body) }.value
    }

    func close() {
        Task.detached { _ = Core.flowRequest(listener, FlowRequest(action: "close", handle: id)) }
    }
}

struct FlowChange: Identifiable {
    let id = UUID()
    let page: FlowPage
    let track: Track
    let block: Bool
    var title: String {
        block ? L("Block this track from recommendations?") : L("Allow this track in recommendations again?")
    }
}

struct FlowControls: View {
    @EnvironmentObject var app: AppState
    let page: FlowPage

    var body: some View {
        Menu {
            ForEach(page.choices) { choice in
                Button(choice.title) { app.loadFlow(choice) }
            }
            if !page.choices.isEmpty {
                Divider()
                Button(L("Flow settings…")) { app.flowOptions = true }
            }
            Button(L("Tune my recommendations")) { app.recommendations = app.recommendationReview() }
            Button(L("New Flow")) { app.loadFlow() }
        } label: {
            Label(L("Flow mixes"), systemImage: "slider.horizontal.3")
        }
        .menuStyle(.borderlessButton)
        .fixedSize()
        .disabled(app.flowWorking)
    }
}

struct FlowReview: View {
    @EnvironmentObject var app: AppState
    let page: FlowPage
    @State private var selected = ""
    @State private var settings: FlowSettings?
    @State private var working = false
    @State private var confirmReset = false
    @State private var message = ""

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Picker(L("Flow mixes"), selection: $selected) {
                ForEach(page.choices) { choice in
                    Text(choice.title).tag(choice.id)
                }
            }
            .disabled(working)
            if let settings, settings.Customizable {
                List {
                    groups(L("Used by Flow"), settings.Considered ?? [])
                    groups(L("Outside this mix"), settings.Excluded ?? [])
                }
            } else {
                Spacer()
                if working { ProgressView().frame(maxWidth: .infinity) }
                Spacer()
            }
            if !message.isEmpty { Text(message).foregroundStyle(.secondary) }
            HStack {
                if settings?.canReset == true {
                    Button(L("Reset groups…")) { confirmReset = true }
                        .disabled(working)
                }
                Spacer()
                Button(L("Done")) { app.flowOptions = false }
                    .keyboardShortcut(.defaultAction)
                    .disabled(working)
            }
        }
        .padding(22)
        .frame(minWidth: 430, minHeight: 350)
        .interactiveDismissDisabled(working)
        .onAppear { selected = page.choices.first?.id ?? "" }
        .onChange(of: selected) { _, _ in read() }
        .alert(L("Reset all group changes for this mix?"), isPresented: $confirmReset) {
            Button(L("Cancel"), role: .cancel) {}
            Button(L("Reset groups"), role: .destructive) { read(reset: true) }
        } message: {
            Text(page.choices.first { $0.id == selected }?.title ?? "")
        }
    }

    private func groups(_ title: String, _ rows: [FlowSettings.Group]) -> some View {
        SwiftUI.Section(title) {
            if rows.isEmpty { Text(L("None")).foregroundStyle(.secondary) }
            ForEach(rows, id: \.ID) { group in
                HStack {
                    Text(group.Title)
                    Spacer()
                    if group.Edited { Text(L("Edited")).foregroundStyle(.secondary) }
                }
            }
        }
    }

    private func read(reset: Bool = false) {
        guard !working, !selected.isEmpty, app.flowPage?.id == page.id,
              !reset || settings?.canReset == true else { return }
        let id = selected
        working = true
        settings = nil
        message = ""
        Task {
            if reset {
                let reply = await page.request(.init(action: "reset", tuner: id, confirmed: true))
                guard app.flowPage?.id == page.id else { return }
                message = reply?.status == "ok" ? L("Flow preferences saved.") : L("Could not confirm the Flow change.")
            }
            let reply = await page.request(.init(action: "settings", tuner: id))
            guard app.flowPage?.id == page.id, selected == id else { return }
            working = false
            guard reply?.status == "ok", let value = reply?.settings else {
                message += (message.isEmpty ? "" : " ") + L("Could not load Flow settings.")
                return
            }
            settings = value
            if !value.Customizable {
                message += (message.isEmpty ? "" : " ") + L("This mix has no adjustable groups.")
            }
        }
    }
}

struct FlowChangeSheet: View {
    @EnvironmentObject var app: AppState
    let change: FlowChange

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text(change.title).font(.headline)
            Text(change.track.name).lineLimit(2)
            Text(change.track.artistLine).foregroundStyle(.secondary).lineLimit(2)
            HStack {
                Spacer()
                Button(L("Cancel")) { app.flowChange = nil }.keyboardShortcut(.cancelAction)
                Button(change.block ? L("Block track") : L("Allow track")) {
                    app.submitFlowChange(change)
                }
                .buttonStyle(.borderedProminent)
            }
        }
        .padding(22)
        .frame(width: 416)
    }
}
