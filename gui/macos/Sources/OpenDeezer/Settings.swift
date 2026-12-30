import SwiftUI
import AppKit

// AppSettings is the small, JSON-persisted preferences blob, stored alongside
// arl.txt in ~/.config/opendeezer/settings.json.
struct AppSettings: Codable {
    // Quality level: 0 = Normal (MP3 128), 1 = High (MP3 320), 2 = HiFi (FLAC).
    var quality: Int = 1
    // Keep playing in background: closing the window hides to the tray instead
    // of quitting.
    var closeToTray: Bool = true
    // Gapless playback (engine swaps preloaded tracks with no silence).
    var gapless: Bool = true
    // Crossfade duration in ms (0 = off). Applied to the engine on launch.
    var crossfadeMS: Int = 0

    enum CodingKeys: String, CodingKey { case quality, closeToTray, gapless, crossfadeMS }

    init() {}

    // Tolerant decode so older settings.json files (without the v0.4 keys) load.
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        quality = try c.decodeIfPresent(Int.self, forKey: .quality) ?? 1
        closeToTray = try c.decodeIfPresent(Bool.self, forKey: .closeToTray) ?? true
        gapless = try c.decodeIfPresent(Bool.self, forKey: .gapless) ?? true
        crossfadeMS = try c.decodeIfPresent(Int.self, forKey: .crossfadeMS) ?? 0
    }

    static var configDir: URL {
        FileManager.default.homeDirectoryForCurrentUser
            .appendingPathComponent(".config/opendeezer", isDirectory: true)
    }
    static var fileURL: URL { configDir.appendingPathComponent("settings.json") }

    static func load() -> AppSettings {
        guard let data = try? Data(contentsOf: fileURL),
              let s = try? JSONDecoder().decode(AppSettings.self, from: data) else {
            return AppSettings()
        }
        return s
    }

    func save() {
        try? FileManager.default.createDirectory(
            at: Self.configDir, withIntermediateDirectories: true)
        let enc = JSONEncoder()
        enc.outputFormatting = [.prettyPrinted, .sortedKeys]
        if let data = try? enc.encode(self) {
            try? data.write(to: Self.fileURL, options: .atomic)
        }
    }
}

// The Settings window (⌘,): a tab for each kind of setting. Every change applies at
// once. What the engine owns (equalizer, downloads, caches, ads, remote control) is
// read when its tab opens, because another client may have changed it.
struct SettingsView: View {
    var body: some View {
        TabView {
            Tab(L("General"), systemImage: "gearshape") { GeneralSettings() }
            Tab(L("Playback"), systemImage: "play.circle") { PlaybackSettings() }
            Tab(L("Equalizer"), systemImage: "slider.vertical.3") { EqualizerSettings() }
            Tab(L("Downloads"), systemImage: "arrow.down.circle") { DownloadSettings() }
            Tab(L("Remote control"), systemImage: "antenna.radiowaves.left.and.right") { RemoteSettings() }
        }
        .formStyle(.grouped)
        .frame(width: 560, height: 480)
    }
}

/// A setting and, in small print, what it does.
private struct SettingLabel: View {
    let title: String
    let note: String
    init(_ title: String, _ note: String) { self.title = title; self.note = note }

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(title)
            Text(note).font(.caption).foregroundStyle(DZ.textSec)
                .fixedSize(horizontal: false, vertical: true)
        }
    }
}

private struct WarningNote: View {
    let text: String
    init(_ text: String) { self.text = text }

    var body: some View {
        Label(text, systemImage: "exclamationmark.triangle.fill")
            .font(.caption).foregroundStyle(DZ.textPri)
    }
}

// MARK: general

private struct GeneralSettings: View {
    @EnvironmentObject var app: AppState
    @State private var adsDisabled = false

    var body: some View {
        Form {
            Toggle(isOn: Binding(get: { app.settings.closeToTray }, set: { app.setCloseToTray($0) })) {
                SettingLabel(L("Keep playing in background"),
                             L("Closing the window hides it to the menu bar instead of quitting."))
            }
            .accessibilityLabel(L("Keep playing in background"))

            // Premium plans carry no ads.
            if !app.isPremium {
                Toggle(isOn: Binding(
                    get: { adsDisabled },
                    set: { on in
                        adsDisabled = on
                        Task.detached { Core.setAdsDisabled(on) }
                    })) {
                    SettingLabel(L("Disable ads"), L("Deezer Free is ad-supported. Reporting your plays — like the official app — credits artists and drives the ads. Disabling this removes ads but stops reporting your plays, which denies artists their play count and breaks Deezer's terms of use. Use at your own risk."))
                }
                .accessibilityLabel(L("Disable ads"))
            }
            Recommendations()
            ListeningPrivacy()
        }
        .task {
            guard !app.isPremium else { return }
            adsDisabled = await Task.detached { Core.adsDisabled() }.value
        }
    }
}

// What Deezer proposes. Kept in the account, not on this Mac.
private struct Recommendations: View {
    @EnvironmentObject var app: AppState
    @State private var filter: AIContentSetting?
    @State private var review: RecommendationReview?

    // The window stays open while the listener changes: the switch is then another
    // account's, or, after a profile switch that failed, has to be read again.
    private var session: [AnyHashable] { [app.accountEpoch, app.listenerGen] }

    var body: some View {
        SwiftUI.Section {
            if let filter { AIContentRow(model: filter).disabled(app.busy) }
            Button(L("Tune my recommendations")) { review = app.recommendationReview() }
                .disabled(app.busy || !app.loggedIn || app.savedOwner.isEmpty)
        }
        .sheet(item: $review) { RecommendationSheet(model: $0) }
        .onAppear(perform: read)
        .onChange(of: session) { read() }
        .onDisappear(perform: close)
    }

    private func read() {
        close()
        filter = app.settingsFilter { filter = nil }
        filter?.refresh()
    }

    private func close() {
        filter?.close()
        filter = nil
    }
}

private struct AIContentRow: View {
    @ObservedObject var model: AIContentSetting

    var body: some View {
        switch model.state {
        case .confirmed(let enabled), .different(let enabled):
            Toggle(isOn: Binding(get: { enabled }, set: { model.change(to: $0) })) { label }
                .accessibilityLabel(L("Filter AI-generated content"))
        case .loading, .saving:
            LabeledContent {
                ProgressView().controlSize(.small)
                    .accessibilityLabel(model.state == .saving ? L("Saving…") : L("Loading filter setting…"))
            } label: { label }
        default:
            LabeledContent { Button(L("Refresh")) { model.refresh() } } label: { label }
        }
        if let notice { WarningNote(notice) }
    }

    private var label: some View {
        SettingLabel(L("Filter AI-generated content"), L("This filter applies to your Deezer account."))
    }

    private var notice: String? {
        switch model.state {
        case .different: return L("Deezer returned a different setting. The switch shows the current value.")
        case .unavailable: return L("Couldn’t load the filter setting.")
        case .rejected: return L("Deezer rejected this change. Refresh to check the setting.")
        case .unconfirmed: return L("The change may have gone through. Refresh to check the setting.")
        default: return nil
        }
    }
}

// What leaves this Mac about the songs played.
private struct ListeningPrivacy: View {
    @EnvironmentObject var app: AppState
    // Private listening, Last.fm, ListenBrainz: 1 on, 0 off, -1 not set up.
    @State private var sharing = (0...2).map { Core.listening($0) }
    @State private var token = ""
    @State private var failed = false

    var body: some View {
        SwiftUI.Section(L("Listening privacy")) {
            Toggle(isOn: shares(0)) {
                SettingLabel(L("Private listening"),
                             L("Private listening pauses Last.fm, ListenBrainz and Discord. Local history stays on."))
            }
            .disabled(sharing[0] < 0)
            .accessibilityLabel(L("Private listening"))
            Toggle(isOn: shares(1)) {
                if sharing[1] < 0 {
                    SettingLabel("Last.fm", L("Set up Last.fm in the terminal app first."))
                } else {
                    Text(verbatim: "Last.fm")
                }
            }
            .disabled(sharing[1] < 0 || sharing[0] == 1)
            .accessibilityLabel(Text(verbatim: "Last.fm"))
            Toggle(isOn: shares(2)) { Text(verbatim: "ListenBrainz") }
                .disabled(sharing[2] < 0 || sharing[0] == 1)
            if sharing[2] < 0 && sharing[0] == 0 {
                HStack {
                    SecureField(L("ListenBrainz user token"), text: $token,
                                prompt: Text(L("ListenBrainz user token")))
                        .labelsHidden()
                    Button(L("Connect")) {
                        failed = !Core.connectListenBrainz(token)
                        token = ""
                        read()
                    }
                    .disabled(token.isEmpty)
                }
            }
            if failed { WarningNote(L("Couldn't save this. Check your account and settings.")) }
        }
        .onChange(of: app.userID) {
            token = ""
            failed = false
            read()
        }
    }

    private func shares(_ i: Int) -> Binding<Bool> {
        Binding(get: { sharing[i] == 1 }, set: { on in
            failed = !Core.setListening(i, on)
            read()
        })
    }
    private func read() { sharing = (0...2).map { Core.listening($0) } }
}

// MARK: playback

private struct PlaybackSettings: View {
    @EnvironmentObject var app: AppState
    @State private var mono = false
    @State private var autoplay = Core.autoplay
    // The engine owns the countdown; this mirrors its "12:34".
    @State private var sleepRemaining = ""
    private let sleepTick = Timer.publish(every: 1, on: .main, in: .common).autoconnect()

    var body: some View {
        Form {
            SwiftUI.Section {
                Picker(L("Audio Quality"), selection: Binding(
                    get: { app.settings.quality }, set: { app.setQuality($0) })) {
                    Text(L("Normal · MP3 128")).tag(0)
                    Text(L("High · MP3 320")).tag(1)
                    Text(L("HiFi · FLAC lossless")).tag(2)
                }
                if let note = app.qualityEntitlementNote { WarningNote(note) }
                Picker(selection: Binding(
                    get: { app.currentAudioDeviceID }, set: { app.setAudioDevice($0) })) {
                    // The engine reports "" as the system default device.
                    if !app.audioDevices.contains(where: { $0.id == app.currentAudioDeviceID }) {
                        Text(L("System Default")).tag(app.currentAudioDeviceID)
                    }
                    ForEach(app.audioDevices) { d in
                        Text(d.isDefault ? Lf("%@ (System Default)", d.name) : d.name).tag(d.id)
                    }
                } label: {
                    SettingLabel(L("Output Device"),
                                 L("Choose where audio plays. Switching takes effect on the next track or seek."))
                }
                .accessibilityLabel(L("Output Device"))
            }
            SwiftUI.Section {
                Toggle(isOn: Binding(get: { app.settings.gapless }, set: { app.setGapless($0) })) {
                    SettingLabel(L("Gapless playback"),
                                 L("Preloads the next track so albums play with no silence between songs."))
                }
                .accessibilityLabel(L("Gapless playback"))
                Toggle(isOn: Binding(
                    get: { autoplay }, set: { autoplay = $0; Core.setAutoplay($0) })) {
                    SettingLabel(L("Autoplay"), L("Keep playing similar tracks when the queue ends."))
                }
                .accessibilityLabel(L("Autoplay"))
                Picker(selection: Binding(
                    get: { app.settings.crossfadeMS }, set: { app.setCrossfadeMS($0) })) {
                    Text(L("Off")).tag(0)
                    Text("3s").tag(3000)
                    Text("6s").tag(6000)
                    Text("12s").tag(12000)
                } label: {
                    SettingLabel(L("Crossfade"), L("Fades the end of one track into the start of the next."))
                }
                .accessibilityLabel(L("Crossfade"))
                Picker(selection: Binding(
                    get: { app.sleepMode },
                    set: { app.setSleepMode($0); updateSleepRemaining() })) {
                    Text(L("Off")).tag(0)
                    ForEach([15, 30, 45, 60], id: \.self) { Text(Lf("%d min", $0)).tag($0) }
                    Text(L("End of track")).tag(-1)
                } label: {
                    SettingLabel(L("Sleep timer"), sleepTimerNote)
                }
                .accessibilityLabel(L("Sleep timer"))
            }
            SwiftUI.Section {
                Toggle(isOn: Binding(get: { app.replayGain }, set: { app.setReplayGain($0) })) {
                    SettingLabel(L("Volume normalization"),
                                 L("Evens out loudness differences between tracks (ReplayGain)."))
                }
                .accessibilityLabel(L("Volume normalization"))
                // An engine-side downmix, independent of the equalizer switch.
                Toggle(isOn: Binding(
                    get: { mono },
                    set: { on in
                        mono = on
                        Task.detached { Core.setEQMono(on) }
                    })) {
                    SettingLabel(L("Mono audio"),
                                 L("Plays both channels as one — helpful with a single speaker or hearing in one ear."))
                }
                .accessibilityLabel(L("Mono audio"))
            }
        }
        .onAppear { app.loadAudioDevices(); updateSleepRemaining() }
        .onReceive(sleepTick) { _ in updateSleepRemaining() }
        .task { if let st = await Task.detached(operation: { Core.eqState() }).value { mono = st.mono } }
    }

    // The live countdown while a minutes-based timer runs, otherwise a short
    // description of the choice.
    private var sleepTimerNote: String {
        if app.sleepMode == -1 {
            return L("Playback pauses when the current track ends.")
        } else if app.sleepMode > 0 {
            return sleepRemaining.isEmpty
                ? Lp("Fades out and pauses after %d minutes.", app.sleepMode)
                : Lf("Fades out and pauses in %@.", sleepRemaining)
        }
        return L("Automatically pause playback after a set time.")
    }

    private func updateSleepRemaining() {
        guard app.sleepMode > 0, Core.sleepActive() else { sleepRemaining = ""; return }
        let ms = Core.sleepRemainingMS()
        guard ms > 0 else { sleepRemaining = ""; return }
        let secs = Int(ms / 1000)
        sleepRemaining = String(format: "%d:%02d", secs / 60, secs % 60)
    }
}

// MARK: equalizer

// A 10-band graphic equalizer applied and saved by the engine (eq.json). Band
// frequencies and preset names come from it as well; the values here only show
// until the first load.
private struct EqualizerSettings: View {
    @State private var enabled = false
    @State private var preset = "flat"
    @State private var gains = [Double](repeating: 0, count: 10)
    @State private var preamp = 0.0
    @State private var bands: [Double] = [31.5, 63, 125, 250, 500, 1000, 2000, 4000, 8000, 16000]
    @State private var presets = ["flat"]
    // Coalesces slider drags into at most one engine call at a time.
    @State private var pending: (@Sendable () -> Void)?
    @State private var sending = false

    var body: some View {
        Form {
            Toggle(L("Equalizer"), isOn: Binding(
                get: { enabled },
                set: { on in
                    enabled = on
                    Task.detached { Core.setEQEnabled(on) }
                }))
            SwiftUI.Section {
                HStack {
                    Picker(L("Preset"), selection: Binding(get: { preset }, set: { select($0) })) {
                        ForEach(presets, id: \.self) { Text(presetLabel($0)).tag($0) }
                        // Where the selection lands after a manual edit; choosing
                        // it applies nothing.
                        Text(L("Custom")).tag("custom")
                    }
                    Button(L("Reset")) {
                        preamp = 0
                        apply { Core.setEQPreamp(0); Core.setEQPreset("flat") }
                    }
                }
                HStack(spacing: 0) {
                    ForEach(gains.indices, id: \.self) { band($0) }
                }
                .environment(\.layoutDirection, .leftToRight) // low to high in every language
                LabeledContent(L("Preamp")) {
                    HStack {
                        Slider(value: Binding(
                            get: { preamp },
                            set: { v in
                                preamp = v
                                send { Core.setEQPreamp(v) }
                            }), in: -12...12)
                            .accessibilityLabel(L("Preamp"))
                            .accessibilityValue("\(dbLabel(preamp)) dB")
                        Text("\(dbLabel(preamp)) dB").monospacedDigit().foregroundStyle(DZ.textSec)
                            .frame(width: 64, alignment: .trailing)
                            .accessibilityHidden(true)
                    }
                }
            }
            .disabled(!enabled)
        }
        .task { await load() }
    }

    private func band(_ i: Int) -> some View {
        VStack(spacing: 4) {
            Text(dbLabel(gains[i])).monospacedDigit().accessibilityHidden(true)
            VerticalSlider(value: gain(i), range: -12...12,
                           label: "\(hzLabel(bands[i])) Hz", valueText: "\(dbLabel(gains[i])) dB")
                .frame(height: 150)
            Text(hzLabel(bands[i])).accessibilityHidden(true)
        }
        .font(.caption).foregroundStyle(DZ.textSec)
        .frame(maxWidth: .infinity)
    }

    // Values inside ±0.5 dB snap to flat, like the center notch of a hardware
    // equalizer. A manual edit turns the preset into Custom, here and in the engine.
    private func gain(_ i: Int) -> Binding<Double> {
        Binding(
            get: { gains[i] },
            set: { v in
                let db = abs(v) < 0.5 ? 0 : v
                guard gains[i] != db else { return }
                gains[i] = db
                preset = "custom"
                send { Core.setEQBand(i, gainDb: db) }
            })
    }

    private func select(_ name: String) {
        preset = name
        if name != "custom" { apply { Core.setEQPreset(name) } }
    }

    // Another set of gains altogether: an edit still waiting must not follow it.
    private func apply(_ call: @escaping @Sendable () -> Void) {
        pending = nil
        Task {
            await Task.detached(operation: call).value
            await load()
        }
    }

    // Always ends on the latest value: a slider reports continuously during a drag.
    private func send(_ call: @escaping @Sendable () -> Void) {
        pending = call
        flush()
    }

    private func flush() {
        guard !sending, let call = pending else { return }
        pending = nil
        sending = true
        Task {
            await Task.detached(operation: call).value
            sending = false
            flush()
        }
    }

    private func load() async {
        guard let st = await Task.detached(operation: { Core.eqState() }).value else { return }
        enabled = st.enabled
        preamp = st.preampDb
        preset = st.preset
        if st.gainsDb.count == gains.count { gains = st.gainsDb }
        if st.bands.count == bands.count { bands = st.bands }
        if !st.presets.isEmpty { presets = st.presets }
    }

    // "bass-boost" -> "Bass Boost" for the preset menu.
    private func presetLabel(_ name: String) -> String {
        name.split(separator: "-")
            .map { $0.prefix(1).uppercased() + $0.dropFirst() }
            .joined(separator: " ")
    }

    // 31.5 -> "31", 250 -> "250", 16000 -> "16k".
    private func hzLabel(_ hz: Double) -> String {
        hz >= 1000 ? "\(Int(hz / 1000))k" : "\(Int(hz))"
    }

    // Signed one-decimal gain, with flat shown as a plain "0".
    private func dbLabel(_ db: Double) -> String {
        db == 0 ? "0" : String(format: "%+.1f", db)
    }
}

/// SwiftUI has no vertical slider. This is the system's.
private struct VerticalSlider: NSViewRepresentable {
    @Binding var value: Double
    let range: ClosedRange<Double>
    let label: String
    let valueText: String

    final class Coordinator: NSObject {
        var changed: (Double) -> Void = { _ in }
        @objc func moved(_ slider: NSSlider) { changed(slider.doubleValue) }
    }
    func makeCoordinator() -> Coordinator { Coordinator() }

    func makeNSView(context: Context) -> NSSlider {
        let s = NSSlider(value: value, minValue: range.lowerBound, maxValue: range.upperBound,
                         target: context.coordinator, action: #selector(Coordinator.moved))
        s.isVertical = true
        s.trackFillColor = NSColor(DZ.fill)
        return s
    }

    func updateNSView(_ s: NSSlider, context: Context) {
        context.coordinator.changed = { value = $0 }
        s.doubleValue = value
        s.isEnabled = context.environment.isEnabled
        // The cell is what VoiceOver reads.
        s.cell?.setAccessibilityLabel(label)
        s.cell?.setAccessibilityValueDescription(valueText)
    }
}

// MARK: downloads

private struct DownloadSettings: View {
    @EnvironmentObject var app: AppState
    @State private var folder = "" // empty: the engine's default folder
    @State private var cacheMB = 0
    private let cachePresets = [128, 256, 512, 1024, 2048]

    var body: some View {
        Form {
            SwiftUI.Section {
                LabeledContent {
                    Button(L("Choose…")) { chooseFolder() }
                } label: {
                    Text(L("Where downloaded tracks are saved."))
                    Text(folder.isEmpty ? L("Default folder") : folder)
                        .lineLimit(1).truncationMode(.middle)
                        .textSelection(.enabled)
                }
                if !app.isPremium { WarningNote(L("Requires a paid Deezer plan")) }
            }
            SwiftUI.Section {
                Picker(selection: Binding(
                    get: { cacheMB },
                    set: { v in
                        cacheMB = v
                        app.setCacheMB(v)
                    })) {
                    Text(L("Off")).tag(0)
                    // A size set in another client that is not one of the presets.
                    if cacheMB != 0 && !cachePresets.contains(cacheMB) {
                        Text(Lf("%d MB", cacheMB)).tag(cacheMB)
                    }
                    ForEach(cachePresets, id: \.self) { Text(Lf("%d MB", $0)).tag($0) }
                } label: {
                    SettingLabel(L("Stream cache"),
                                 L("On-disk cache for streamed audio (0 = off). Applies immediately."))
                }
                .accessibilityLabel(L("Stream cache"))
            }
            SwiftUI.Section(L("Library files")) { LibraryFilesCard() }
            CacheContents(app: app)
        }
        .task {
            app.refreshOfflineIDs()
            (folder, cacheMB) = await Task.detached { (Core.downloadDir(), Core.mediaCacheMB()) }.value
        }
    }

    private func chooseFolder() {
        let panel = NSOpenPanel()
        panel.canChooseDirectories = true
        panel.canChooseFiles = false
        panel.allowsMultipleSelection = false
        panel.prompt = L("Choose")
        if !folder.isEmpty { panel.directoryURL = URL(fileURLWithPath: folder) }
        guard panel.runModal() == .OK, let url = panel.url else { return }
        if Core.setDownloadDir(url.path) { folder = Core.downloadDir() }
    }
}

private struct CacheContents: View {
    @ObservedObject var app: AppState
    @State private var confirming = false

    var body: some View {
        SwiftUI.Section {
            if let cache = app.cacheSnapshot, !cache.tracks.isEmpty {
                ForEach(cache.tracks) { t in
                    LabeledContent {
                        Button(L("Remove")) { app.removeCached(t.id) }
                            .accessibilityLabel("\(L("Remove")), \(t.title.isEmpty ? t.id : t.title)")
                    } label: {
                        Text(t.title.isEmpty ? t.id : t.title).lineLimit(1)
                        Text(t.artist).lineLimit(1)
                    }
                }
                LabeledContent(Lf("%@ stored", Self.byteText(cache.bytes))) {
                    Button(L("Clear cache")) { confirming = true }
                        .alert(L("Clear cache?"), isPresented: $confirming) {
                            Button(L("Clear cache"), role: .destructive) { app.clearCache() }
                            Button(L("Cancel"), role: .cancel) {}
                        } message: {
                            Text(L("Cached tracks and offline collections will be deleted for every profile on this Mac."))
                        }
                }
            } else {
                Text(L("Nothing is cached.")).foregroundStyle(DZ.textSec)
            }
        } header: {
            Text(L("Cached tracks"))
        }
    }

    private static func byteText(_ n: Int64) -> String {
        let f = ByteCountFormatter()
        f.countStyle = .file
        return f.string(fromByteCount: n)
    }
}

// MARK: remote control

// Where Connect looks for players, and the players of the tailnet it lists. The
// settings are the terminal client's; what an environment variable sets stays as it is.
private struct TailnetPlayers: View {
    @State private var on = false
    @State private var peers: [String] = []
    @State private var managed: [String] = []
    @State private var address = ""
    @State private var refused = false

    var body: some View {
        SwiftUI.Section {
            Picker(selection: Binding(get: { on }, set: { on = $0; apply(on: $0) })) {
                Text(L("On this network")).tag(false)
                Text(verbatim: "Tailscale").tag(true)
            } label: {
                SettingLabel(L("Find devices"),
                             L("With Tailscale, Connect lists the players below instead of searching your network."))
            }
            .accessibilityLabel(L("Find devices"))
            .disabled(managed.contains("provider"))
            if on {
                ForEach(peers, id: \.self) { peer in
                    HStack {
                        Text(peer).textSelection(.enabled)
                        Spacer()
                        Button(L("Remove")) { apply(remove: peer) }
                            .accessibilityLabel(L("Remove") + " " + peer)
                    }
                }
                .disabled(managed.contains("peers"))
                HStack {
                    TextField(L("Address of a player"), text: $address,
                              prompt: Text(verbatim: "https://desk.example.ts.net:8443"))
                        .onSubmit(add)
                    Button(L("Add"), action: add)
                        .disabled(address.trimmingCharacters(in: .whitespaces).isEmpty)
                }
                .disabled(managed.contains("peers"))
                if refused {
                    WarningNote(L("Type the full HTTPS address the player shows."))
                }
            }
            if !managed.isEmpty {
                Text(L("Partly set by environment variables."))
                    .font(.caption).foregroundStyle(DZ.textSec)
            }
        }
        .task { await load() }
    }

    private func add() {
        let typed = address.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !typed.isEmpty else { return }
        apply(add: typed)
    }

    // One change at a time, each on the addresses that the one before it saved.
    private static let changes = DispatchQueue(label: "tailnet settings")

    // The engine checks an address and gives back its exact form.
    private func apply(on: Bool? = nil, add: String? = nil, remove: String? = nil) {
        Task {
            let saved = await withCheckedContinuation { done in
                Self.changes.async {
                    var peers: [String]?
                    if add != nil || remove != nil {
                        peers = (Core.tailnetStatus()?.config.peers ?? []).filter { $0 != remove }
                        if let add { peers?.append(add) }
                    }
                    done.resume(returning: Core.applyTailnet(on: on, peers: peers))
                }
            }
            refused = !saved
            if saved, add != nil { address = "" }
            await load()
        }
    }

    private func load() async {
        guard let s = await Task.detached(operation: { Core.tailnetStatus() }).value else { return }
        (on, peers, managed) = (s.on, s.config.peers, s.managed)
    }
}

// The control API, used by other OpenDeezer clients on the network, and the Phone
// Remote, which runs on the same server. Applying the configuration restarts that
// server and drops a paired phone, so it only happens when something changed.
private struct RemoteSettings: View {
    private struct Config: Equatable {
        var enabled = false, lan = false
        var addr = ""  // a custom address set in another client stays as it is
        var token = ""
    }
    @State private var config = Config()
    @State private var applied = Config()
    @FocusState private var tokenFocused: Bool

    @State private var requirePairing = false
    @State private var phoneOn = false
    @State private var phoneCode = ""
    @State private var connectCode = "" // for the other devices, while they need one
    @State private var phoneURL = ""
    @State private var phoneQR: NSImage?

    var body: some View {
        Form {
            SwiftUI.Section {
                Toggle(isOn: $config.enabled) {
                    SettingLabel(L("Remote control"), L("Lets other devices control playback over the network."))
                }
                .accessibilityLabel(L("Remote control"))
                Toggle(L("Allow on local network (LAN)"), isOn: Binding(
                    get: { config.lan },
                    set: { config.lan = $0; config.addr = $0 ? ":7654" : "" }))
                    .disabled(!config.enabled)
                // Applied when it is complete, not at each letter.
                TextField(L("Access token"), text: $config.token, prompt: Text(L("None")))
                    .focused($tokenFocused)
                    .onSubmit(apply)
                    .disabled(!config.enabled)
            }
            SwiftUI.Section {
                Toggle(isOn: Binding(
                    get: { phoneOn },
                    set: { on in
                        phoneOn = on
                        Core.setWebRemoteEnabled(on)
                        Task { await loadPhone() }
                    })) {
                    SettingLabel(L("Phone Remote"),
                                 L("Scan with your phone (same Wi-Fi), then enter the code."))
                }
                .accessibilityLabel(L("Phone Remote"))
                if phoneOn, !phoneURL.isEmpty {
                    VStack(spacing: 8) {
                        if let phoneQR {
                            Image(nsImage: phoneQR)
                                .resizable()
                                .interpolation(.none)
                                .frame(width: 160, height: 160)
                                .clipShape(RoundedRectangle(cornerRadius: 10))
                                .accessibilityLabel(L("QR code with the address of the remote"))
                        }
                        if !phoneCode.isEmpty {
                            Text(phoneCode).font(.system(size: 32, weight: .bold, design: .monospaced))
                        }
                        if !connectCode.isEmpty {
                            Text(Lf("Code for other devices: %@", connectCode)).monospacedDigit()
                                .textSelection(.enabled)
                        }
                        Text(phoneURL).font(.caption).foregroundStyle(DZ.textSec)
                            .textSelection(.enabled)
                    }
                    .frame(maxWidth: .infinity)
                }
                // Applies at once and leaves the phone paired. Goes back when it
                // could not be saved.
                Toggle(isOn: Binding(
                    get: { requirePairing },
                    set: { on in
                        requirePairing = on
                        Task {
                            requirePairing = await Task.detached {
                                Core.setRequirePairing(on) ? on : Core.requirePairing()
                            }.value
                            await loadPhone()
                        }
                    })) {
                    SettingLabel(L("Require pairing"),
                                 L("Other devices need the 6-digit code from the phone remote before they can control this one. A pairing lasts 12 hours and ends when this app restarts."))
                }
                .accessibilityLabel(L("Require pairing"))
            }
            TailnetPlayers()
        }
        .onChange(of: [config.enabled, config.lan]) { apply() }
        .onChange(of: tokenFocused) { if !tokenFocused { apply() } }
        .onDisappear(perform: apply)
        .task {
            if let c = await Task.detached(operation: { Core.controlConfig() }).value {
                applied = Config(enabled: c.enabled, lan: c.lan, addr: c.addr, token: c.token)
                config = applied
            }
            requirePairing = await Task.detached { Core.requirePairing() }.value
            await loadPhone()
        }
    }

    private func apply() {
        guard config != applied else { return }
        applied = config
        Core.setControlConfig(enabled: config.enabled, addr: config.addr, token: config.token)
        Task { await loadPhone() } // the new server has no phone paired
    }

    private func loadPhone() async {
        let (info, png) = await Task.detached {
            let info = Core.webRemoteInfo()
            return (info, info?.enabled == true ? Core.webRemoteQRPNG() : nil)
        }.value
        phoneOn = info?.enabled ?? false
        phoneCode = info?.code ?? ""
        connectCode = info?.connectCode ?? ""
        phoneURL = info?.url ?? ""
        phoneQR = png.flatMap { NSImage(data: $0) }
    }
}
