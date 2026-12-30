import SwiftUI

private let exportFormats = ["MP3 · 128 kbps", "MP3 · 320 kbps", "FLAC"]

private func exportMessage(_ key: String?) -> LocalizedStringKey {
    switch key {
    case "queued": return "Pending"
    case "running": return "Downloading…"
    case "completed": return "Download finished"
    case "canceled": return "Download cancelled"
    case "premium": return "Requires a paid Deezer plan"
    case "preview": return "Preview only"
    case "permission": return "Cannot write to the download folder."
    case "listener": return "Close Downloads and open it again for this profile."
    case "network_policy": return "Download stopped. Check your connection and try again."
    case "full": return "Remove finished downloads from the list to make space."
    case "read": return "Couldn’t refresh downloads."
    case "changed": return "The download changed. Check its progress."
    case "unconfirmed": return "Check Downloads before trying again."
    default: return "Download failed."
    }
}

struct FileExportView: View {
    @Environment(\.dismiss) private var dismiss
    @EnvironmentObject private var session: SessionStore
    @ObservedObject private var network = DownloadNetwork.shared
    @StateObject private var model: FileExportModel
    @State private var quality = 0
    @State private var grouped = false
    @State private var metadata = false
    @State private var lyrics = false
    @State private var replace = false
    @State private var approval: Approval?
    @Environment(\.scenePhase) private var phase

    private struct Approval: Identifiable {
        let id = UUID()
        let command: ExportCommand
        let permit: DownloadApproval
    }

    init(draft: FileExportSheet) {
        _model = StateObject(wrappedValue: FileExportModel(draft, send: Engine.fileExports) {
            let session = SessionStore.shared
            return session.listenerEpoch == draft.epoch && session.savedOwner == draft.listener &&
                Engine.libraryListener == draft.listener && DownloadStore.shared.exportSheet?.id == draft.id
        })
    }

    var body: some View {
        NavigationStack {
            List {
                if let issue = model.issue {
                    Section {
                        Label(exportMessage(issue), systemImage: "exclamationmark.triangle")
                    }
                }
                if model.editing {
                    options
                } else if model.jobs.isEmpty && model.ready && model.issue == nil {
                    ContentUnavailableView("No downloads", systemImage: "arrow.down.to.line",
                                           description: Text("Choose Download on a track, album or playlist."))
                } else {
                    ForEach(model.jobs.reversed(), id: \.job) { job in
                        jobSection(job)
                    }
                }
                if model.busy || (!model.ready && model.issue == nil) { ProgressView() }
            }
            .navigationTitle(model.editing ? Text("Download") : Text("Downloads"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } }
            }
            .task(id: phase) {
                guard phase == .active else { return }
                if model.editing {
                    let route = network.route
                    let level = route.quality(wifiLevel: AudioPrefs.savedWiFiQuality(), cellularLevel: AudioPrefs.cellularQuality)
                    if !initialized {
                        quality = min(max(level, 0), session.account?.canHifi == true ? 2 : 1)
                        if quality == 1 && session.account?.canHq != true { quality = 0 }
                        initialized = true
                    }
                }
                while !Task.isCancelled {
                    if !model.editing || !model.ready { await model.refresh() }
                    if model.issue == "listener" { return }
                    try? await Task.sleep(for: .seconds(1))
                }
            }
            .onDisappear {
                approval = nil
                model.retire()
            }
            .alert(item: $approval) { choice in
                Alert(title: Text("Download on a metered connection?"),
                      message: Text("This download uses your data allowance. Charges may apply."),
                      primaryButton: .default(Text("Download")) {
                          model.submit(choice.command, approval: choice.permit)
                      }, secondaryButton: .cancel())
            }
        }
    }

    @State private var initialized = false

    private func approve(_ input: ExportCommand) {
        guard network.allowed, approval == nil else { return }
        let permit = network.capture()
        if network.route.metered {
            approval = Approval(command: input, permit: permit)
        } else {
            model.submit(input, approval: permit)
        }
    }

    @ViewBuilder private var options: some View {
        Section {
            Text(verbatim: model.draft.title).font(.headline)
            Picker("Download quality", selection: $quality) {
                Text(verbatim: exportFormats[0]).tag(0)
                if session.account?.canHq == true { Text(verbatim: exportFormats[1]).tag(1) }
                if session.account?.canHifi == true { Text(verbatim: exportFormats[2]).tag(2) }
            }
            Toggle("Artist and album folders", isOn: $grouped).tint(Palette.fill)
            Toggle("Fetch extra tags", isOn: $metadata).tint(Palette.fill)
            Toggle("Embed lyrics", isOn: $lyrics).tint(Palette.fill)
        } footer: {
            Text("Share a finished song to save it in Files.")
        }
        Section {
            Toggle("Replace existing files", isOn: $replace).tint(Palette.fill)
        } footer: {
            if replace { Text("Matching files will be overwritten.") }
            else { Text("Existing files keep their current quality and tags.") }
        }
        Section {
            if !network.allowed { Text(network.reason).foregroundStyle(.secondary) }
            Button("Download") {
                approve(ExportCommand(action: "enqueue", kind: model.draft.kind, id: model.draft.source,
                    directory: FileExportSheet.folder.path,
                    pattern: grouped ? "{artist}/{album}/{number} {title}" : "",
                    quality: quality, metadata: metadata, lyrics: lyrics, replace: replace))
            }
            .disabled(!network.allowed || !model.ready || model.busy)
        }
        .disabled(model.busy)
    }

    private func jobName(_ job: FileJob) -> String {
        if model.submittedJob == job.job && !model.draft.title.isEmpty { return model.draft.title }
        if model.selected == job.job && job.kind == "track", let first = model.rows.first, !first.title.isEmpty {
            return first.title
        }
        let kind: String
        switch job.kind {
        case "album": kind = String(localized: "Album")
        case "playlist": kind = String(localized: "Playlist")
        default: kind = String(localized: "Track")
        }
        return kind + " " + job.id + " · #" + job.job
    }

    @ViewBuilder private func jobSection(_ job: FileJob) -> some View {
        let expanded = model.selected == job.job
        Section {
            Button {
                model.select(expanded ? nil : job.job)
            } label: {
                VStack(alignment: .leading, spacing: 6) {
                    HStack {
                        Text(verbatim: jobName(job)).font(.headline)
                        Spacer()
                        Image(systemName: expanded ? "chevron.up" : "chevron.down").font(.caption)
                            .accessibilityHidden(true)
                    }
                    Text(exportMessage(job.code ?? job.state))
                    if job.count > 0 {
                        ProgressView(value: Double(job.completed), total: Double(job.count))
                        Text(verbatim: "\(job.completed) / \(job.count)").monospacedDigit()
                    }
                    if exportFormats.indices.contains(job.quality) { Text(verbatim: exportFormats[job.quality]) }
                }
                .font(.subheadline)
                .foregroundStyle(.primary)
                .frame(maxWidth: .infinity, alignment: .leading)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityValue(Text(expanded ? "Expanded" : "Collapsed"))
            if expanded {
                ForEach(model.rows, id: \.index) { row in fileRow(row) }
                if job.count > 100 {
                    HStack {
                        Button("Previous") { model.select(job.job, offset: model.offset - 100) }
                            .disabled(model.offset == 0)
                        Spacer()
                        Button("Next") { model.select(job.job, offset: model.offset + 100) }
                            .disabled(model.offset + 100 >= job.count)
                    }.buttonStyle(.borderless)
                }
            }
            if job.active {
                Button("Cancel download", role: .destructive) {
                    model.submit(ExportCommand(action: "cancel", job: job.job))
                }
            } else {
                if job.retryable {
                    if !network.allowed { Text(network.reason).foregroundStyle(.secondary) }
                    Button("Retry") { approve(ExportCommand(action: "retry", job: job.job)) }
                        .disabled(!network.allowed)
                }
                Button("Remove from List") { model.submit(ExportCommand(action: "remove", job: job.job)) }
            }
        }
        .disabled(model.busy || !model.ready)
    }

    @ViewBuilder private func fileRow(_ row: FileRow) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            Text(verbatim: "\(row.index). " + (row.title.isEmpty ? row.id : row.title))
            Text(exportMessage(row.code ?? row.state)).font(.footnote).foregroundStyle(.secondary)
            if row.state == "running" {
                if row.total > 0 {
                    ProgressView(value: Double(min(row.bytes, row.total)), total: Double(row.total))
                }
                Text(ByteCountFormatter.string(fromByteCount: row.bytes, countStyle: .file)).font(.footnote)
            }
            if row.state == "completed", let path = row.path, !path.isEmpty {
                ShareLink(item: URL(fileURLWithPath: path)) {
                    Label(URL(fileURLWithPath: path).lastPathComponent, systemImage: "square.and.arrow.up")
                        .font(.footnote)
                }
            }
        }
    }
}
