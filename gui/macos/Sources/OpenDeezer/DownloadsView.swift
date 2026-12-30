import SwiftUI
import AppKit

private let formats = [L("Normal · MP3 128"), L("High · MP3 320"), L("HiFi · FLAC lossless")]

private func message(_ code: String?) -> String {
    switch code {
    case "premium": return L("Requires a paid Deezer plan")
    case "preview": return L("Preview only")
    case "permission": return L("Choose a writable download folder in Settings.")
    case "listener": return L("The profile changed. Sign in again to see downloads.")
    case "full": return L("The queue is full. Remove finished downloads from the list to make space.")
    case "unconfirmed": return L("Check Downloads before trying again.")
    case "changed": return L("Refresh to see the latest progress.")
    default: return L("Download failed.")
    }
}

private func phase(_ state: String, _ code: String?) -> String {
    switch state {
    case "queued": return L("Pending")
    case "running": return L("Downloading…")
    case "completed": return L("Download finished")
    case "canceled": return L("Download cancelled")
    case "failed": return message(code)
    default: return L("Unknown")
    }
}

struct ExportSheet: View {
    @EnvironmentObject private var app: AppState
    let draft: ExportDraft
    @ObservedObject var model: FileDownloads
    @State private var directory = ""
    @State private var quality = 0
    @State private var grouped = false
    @State private var metadata = false
    @State private var lyrics = false
    @State private var replace = false

    private func start() {
        guard app.exportDraft?.id == draft.id, app.exportSession === model,
              !app.busy, !directory.isEmpty else { return }
        let request = ExportCommand(action: "enqueue", kind: draft.kind, id: draft.source,
                                    directory: directory, pattern: grouped ? "{artist}/{album}/{number} {title}" : "",
                                    quality: quality, metadata: metadata, lyrics: lyrics, replace: replace)
        model.submit(request, title: draft.title) {
            app.endExport(draft, showJobs: true)
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text(draft.title).font(.title2.bold()).lineLimit(2)
            Form {
                Picker(L("Download quality"), selection: $quality) {
                    Text(formats[0]).tag(0)
                    if app.account?.canHq == true { Text(formats[1]).tag(1) }
                    if app.account?.canHifi == true { Text(formats[2]).tag(2) }
                }
                LabeledContent(L("Download folder")) {
                    Text(directory.isEmpty ? L("Loading…") : directory)
                        .lineLimit(2).truncationMode(.middle).textSelection(.enabled)
                }
                Picker(L("File name"), selection: $grouped) {
                    Text(L("Artist and title")).tag(false)
                    Text(L("Artist / Album / Number and title")).tag(true)
                }
                Toggle(L("Fetch extra tags"), isOn: $metadata)
                Toggle(L("Embed lyrics"), isOn: $lyrics)
                Toggle(L("Replace existing files"), isOn: $replace)
                Text(replace ? L("Matching files will be overwritten.") : L("Existing files keep their current quality and tags."))
                    .foregroundStyle(.secondary)
            }
            .formStyle(.grouped).disabled(model.working)
            if let issue = model.issue {
                HStack {
                    Text(message(issue)).fixedSize(horizontal: false, vertical: true)
                    if !model.ready && !model.retired && !model.working {
                        Button(L("Refresh")) { Task { await model.refresh() } }
                    }
                }
            }
            HStack {
                Spacer()
                Button(L("Cancel")) { app.endExport(draft) }.keyboardShortcut(.cancelAction)
                    .disabled(model.working)
                Button(L("Download"), action: start)
                    .keyboardShortcut(.return, modifiers: replace ? .command : [])
                    .disabled(!model.ready || app.busy || directory.isEmpty)
            }
        }
        .padding(22).frame(width: 520, height: 508)
        .interactiveDismissDisabled(model.working)
        .task {
            quality = min(max(app.settings.quality, 0), app.account?.canHifi == true ? 2 : 1)
            if quality == 1 && app.account?.canHq != true { quality = 0 }
            directory = await Task.detached { Core.downloadDir() }.value
            guard !Task.isCancelled, app.exportDraft?.id == draft.id else { return }
            model.clearIssue()
            await model.refresh()
        }
    }
}

struct DownloadsView: View {
    @EnvironmentObject private var app: AppState
    @ObservedObject var model: FileDownloads
    @Environment(\.scenePhase) private var phaseOfWindow
    @State private var narrow = false

    private func title(_ job: FileJob) -> String {
        if let name = model.name(job), !name.isEmpty { return name }
        switch job.kind {
        case "album": return Lf("Album · %@", job.id)
        case "playlist": return Lf("Playlist · %@", job.id)
        default: return Lf("Track %@", job.id)
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack {
                Text(L("Downloads")).font(.largeTitle.bold()).accessibilityAddTraits(.isHeader)
                Spacer()
                Button { Task { model.clearIssue(); await model.refresh() } } label: {
                    Label(L("Refresh"), systemImage: "arrow.clockwise")
                }.disabled(model.working || model.retired)
            }
            if let issue = model.issue {
                Text(message(issue)).foregroundStyle(.secondary).textSelection(.enabled)
            }
            if model.jobs.isEmpty {
                if model.issue == nil {
                    if !model.working && model.ready {
                        ContentUnavailableView {
                            Label(L("No downloads"), systemImage: "arrow.down.to.line")
                        } description: {
                            Text(L("Choose Download on a track, album or playlist."))
                        }
                    } else { ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity) }
                }
                Spacer()
            } else {
                if narrow {
                    VSplitView {
                        jobList.frame(minHeight: 90, idealHeight: 150, maxHeight: 240)
                        if let job = model.current {
                            detail(job).padding(.top, 10)
                                .frame(maxWidth: .infinity, minHeight: 200, maxHeight: .infinity, alignment: .topLeading)
                        }
                    }
                } else {
                    HSplitView {
                        jobList.frame(minWidth: 150, idealWidth: 200, maxWidth: 310)
                        if let job = model.current {
                            detail(job).padding(.leading, 14)
                                .frame(minWidth: 296, maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                        }
                    }
                }
            }
        }
        .padding(.horizontal, 22).padding(.top, 16).padding(.bottom, 24)
        // The two columns need 490 points; beside the queue or the lyrics there are fewer.
        .frame(minWidth: 0, maxWidth: .infinity)
        .onGeometryChange(for: Bool.self) { $0.size.width < 500 } action: { narrow = $0 }
        .task(id: phaseOfWindow) {
            guard phaseOfWindow == .active else { return }
            while !Task.isCancelled && !model.retired {
                await model.refresh()
                try? await Task.sleep(for: .seconds(1))
            }
        }
    }

    private var jobList: some View {
        List(selection: Binding(get: { model.selected }, set: { model.select($0) })) {
            ForEach(model.jobs, id: \.job) { job in
                VStack(alignment: .leading, spacing: 5) {
                    Text(title(job)).lineLimit(2)
                    Text(phase(job.state, job.code)).font(.caption).foregroundStyle(.secondary)
                    if job.count > 0 {
                        Text(Lf("%d of %d tracks", job.completed, job.count)).font(.caption).monospacedDigit()
                    }
                }.padding(.vertical, 4).tag(job.job)
            }
        }
        .listStyle(.inset).disabled(model.working)
    }

    private func detail(_ job: FileJob) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(title(job)).font(.title3.bold()).lineLimit(2)
            Text(job.directory).lineLimit(2).truncationMode(.middle).textSelection(.enabled)
                .font(.callout).foregroundStyle(.secondary)
            HStack {
                Text(formats.indices.contains(job.quality) ? formats[job.quality] : L("Unknown"))
                Spacer()
                if job.failed > 0 { Text(Lf("%d failed", job.failed)) }
            }.font(.caption)
            if job.count > 0 {
                ProgressView(value: Double(job.completed), total: Double(job.count))
                    .accessibilityLabel(L("Tracks"))
            }
            ViewThatFits(in: .horizontal) {
                HStack { actions(job) }
                VStack(alignment: .leading) { actions(job) }
            }
            .disabled(!model.ready)
            List(model.rows, id: \.index) { row in
                VStack(alignment: .leading, spacing: 4) {
                    Text("\(row.index). \(row.title.isEmpty ? row.id : row.title)").lineLimit(2)
                    HStack {
                        Text(phase(row.state, row.code)).foregroundStyle(.secondary)
                        Spacer()
                        if row.bytes > 0 {
                            Text(transferSize(row)).monospacedDigit()
                        }
                        if let path = row.path, row.state == "completed", path.hasPrefix("/") {
                            Button {
                                guard app.exportSession === model, !model.retired else { return }
                                NSWorkspace.shared.activateFileViewerSelecting([URL(fileURLWithPath: path)])
                            } label: {
                                Label(L("Show in Finder"), systemImage: "folder").labelStyle(.iconOnly)
                            }.buttonStyle(.borderless).help(L("Show in Finder"))
                        }
                    }.font(.caption)
                    if row.state == "running", row.total > 0 {
                        ProgressView(value: Double(min(row.bytes, row.total)), total: Double(row.total))
                            .accessibilityLabel(row.title)
                    }
                }.padding(.vertical, 3)
            }.listStyle(.plain).id("\(job.job)-\(model.offset)")
            if job.count > 100 {
                HStack {
                    Button(L("Previous")) { model.select(job.job, page: model.offset - 100) }
                        .disabled(model.offset == 0)
                    Spacer()
                    Text("\(model.offset + 1)–\(min(job.count, model.offset + 100)) / \(job.count)").monospacedDigit()
                    Spacer()
                    Button(L("Next")) { model.select(job.job, page: model.offset + 100) }
                        .disabled(model.offset + 100 >= job.count)
                }.disabled(model.working)
            }
        }
    }

    @ViewBuilder private func actions(_ job: FileJob) -> some View {
        if job.active {
            Button(L("Cancel download"), role: .destructive) {
                model.submit(ExportCommand(action: "cancel", job: job.job))
            }
        } else {
            if job.retryable {
                Button(L("Retry")) { model.submit(ExportCommand(action: "retry", job: job.job)) }
            }
            Button(L("Remove from List")) { model.submit(ExportCommand(action: "remove", job: job.job)) }
                .help(L("Keep the files and remove this entry."))
        }
    }

    private func transferSize(_ row: FileRow) -> String {
        let done = ByteCountFormatter.string(fromByteCount: row.bytes, countStyle: .file)
        guard row.total > 0 else { return done }
        return done + " / " + ByteCountFormatter.string(fromByteCount: row.total, countStyle: .file)
    }
}
