import SwiftUI
import UIKit

/// Sleep-timer choices offered in Settings. Raw value is the minute count;
/// `.off` cancels and `.endOfTrack` stops when the current track finishes.
private enum SleepOption: Int, CaseIterable, Identifiable {
    case off = 0
    case min15 = 15
    case min30 = 30
    case min45 = 45
    case min60 = 60
    case endOfTrack = -1

    var id: Int { rawValue }
    var label: String {
        switch self {
        case .off: return String(localized: "Off")
        case .endOfTrack: return String(localized: "End of Track")
        default: return String(localized: "\(rawValue) min")
        }
    }
}

struct SettingsView: View {
    @EnvironmentObject private var session: SessionStore
    @EnvironmentObject private var updates: UpdateStore
    @StateObject private var hosts = RemoteHostStore.shared
    @StateObject private var contentFilter = AIContentSetting()
    @State private var settingsVisible = false
    @Environment(\.dismiss) private var dismiss

    @State private var quality = AudioPrefs.quality
    @State private var cellularQuality = AudioPrefs.cellularQuality
    @State private var wifiOnly = AudioPrefs.wifiOnly
    @State private var gapless = AudioPrefs.gapless
    @State private var autoplay = false
    @State private var replayGain = AudioPrefs.replayGain
    @State private var crossfadeMs = Double(AudioPrefs.crossfadeMs)
    @State private var sleepOption: SleepOption = .off
    // Engine-owned (media.json); loaded on appear. A change applies immediately.
    @State private var mediaCacheMB = 0

    @StateObject private var listening = ListeningSettings()
    @State private var remoteInfo: WebRemoteInfo?
    @State private var qrImage: UIImage?
    @State private var connectInfo: ConnectHostInfo?
    // Engine-owned (control config); loaded on appear, applied immediately.
    @State private var requirePairing = false

    // Engine-owned, loaded on appear: the Free-tier ads / play-reporting
    // opt-out (shown only for a Free account).
    @State private var adsDisabled = false

    private let qualities: [(Int, LocalizedStringKey, String)] = [
        (0, "Normal", "MP3 · 128 kbps"),
        (1, "High", "MP3 · 320 kbps"),
        (2, "HiFi", "FLAC"),
    ]

    /// A paid plan (Premium / Family / HiFi). Downloads and the HiFi/HQ tiers
    /// need one; Free streams full-length at standard quality (128 kbps) and is
    /// the only tier that sees the ads opt-out.
    private var isPremium: Bool { session.account?.premium ?? false }

    var body: some View {
        NavigationStack {
            List {
                ListenerSettings().environmentObject(session)
                if let account = session.account {
                    Section {
                        HStack {
                            VStack(alignment: .leading, spacing: 2) {
                                Text(account.name).font(.headline)
                                Text(account.offer).font(.caption).foregroundStyle(.secondary)
                                // Free accounts stream full-length at standard
                                // quality (128 kbps); HiFi/HQ need a paid plan.
                                if !isPremium {
                                    Text("Free account · standard quality (128 kbps)")
                                        .font(.caption2)
                                        .foregroundStyle(Palette.accent)
                                }
                            }
                            Spacer()
                        }
                    }
                }

                Section {
                    qualityPicker("Wi-Fi", selection: $quality)
                    qualityPicker("Mobile data", selection: $cellularQuality)
                    if let account = session.account, !account.canHq || !account.canHifi {
                        Text("High and HiFi require a compatible plan.")
                            .font(.caption).foregroundStyle(.secondary)
                    }
                    Toggle("Download only on Wi-Fi", isOn: $wifiOnly).tint(Palette.fill)
                } header: { Text("Audio Quality") } footer: {
                    Text("Quality changes apply to future songs. Playing and preloaded songs keep their current quality.")
                }
                .onChange(of: quality) { _, level in
                    AudioPrefs.quality = level
                    DownloadNetwork.shared.apply()
                }
                .onChange(of: cellularQuality) { _, level in
                    AudioPrefs.cellularQuality = level
                    DownloadNetwork.shared.apply()
                }
                .onChange(of: wifiOnly) { _, enabled in
                    AudioPrefs.wifiOnly = enabled
                    DownloadNetwork.shared.apply()
                }

                Section {
                    NavigationLink("Tune my recommendations") {
                        RecommendationsView(session: session)
                    }
                }

                AIContentSection(model: contentFilter)

                ListeningSection(model: listening)

                Section("Playback") {
                    Toggle("Gapless Playback", isOn: $gapless).tint(Palette.fill)
                        .onChange(of: gapless) { _, value in AudioPrefs.gapless = value; Engine.setGapless(value) }
                    Toggle(isOn: Binding(get: { autoplay }, set: { autoplay = $0; Engine.setAutoplay($0) })) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("Autoplay")
                            Text("Keep playing similar tracks when the queue ends.")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                    }
                    .tint(Palette.fill)
                    Toggle("ReplayGain", isOn: $replayGain).tint(Palette.fill)
                        .onChange(of: replayGain) { _, value in AudioPrefs.replayGain = value; Engine.setReplayGain(value) }
                    VStack(alignment: .leading) {
                        HStack {
                            Text("Crossfade")
                            Spacer()
                            Text(crossfadeMs == 0 ? String(localized: "Off") : String(localized: "\(Int(crossfadeMs / 1000))s"))
                                .foregroundStyle(.secondary)
                        }
                        Slider(value: $crossfadeMs, in: 0...12000, step: 1000)
                            .tint(Palette.fill)
                            .accessibilityLabel("Crossfade")
                            .accessibilityValue(crossfadeMs == 0
                                                ? String(localized: "Off")
                                                : String(localized: "\(Int(crossfadeMs / 1000))s"))
                            .onChange(of: crossfadeMs) { _, value in AudioPrefs.crossfadeMs = Int(value); Engine.setCrossfadeMS(Int(value)) }
                    }
                    NavigationLink("Equalizer") { EqualizerView() }
                }

                Section {
                    Picker("Stream cache", selection: $mediaCacheMB) {
                        ForEach(cacheOptions, id: \.self) { mb in
                            Text(mb == 0 ? String(localized: "Off") : String(localized: "\(mb) MB")).tag(mb)
                        }
                    }
                    .onChange(of: mediaCacheMB) { _, value in
                        Task { await Engine.setMediaCacheMB(value) }
                    }
                } header: {
                    Text("Streaming")
                } footer: {
                    Text("Cache raw stream data on disk to cut re-buffering and data use when replaying tracks. 0 turns it off. Applies immediately.")
                }

                if isPremium {
                    Section {
                        Text(verbatim: FileExportSheet.folder.path)
                            .font(.footnote.monospaced())
                            .foregroundStyle(.secondary)
                            .lineLimit(2)
                            .truncationMode(.middle)
                            .textSelection(.enabled)
                    } header: {
                        Text("Downloads")
                    } footer: {
                        Text("Share a finished song to save it in Files.")
                    }
                }

                LibraryFilesSection()

                // Disable ads — Deezer Free only (paid plans carry no ads). The
                // opt-out is engine-owned; loaded on appear, applied immediately.
                if !isPremium {
                    Section {
                        Toggle(isOn: $adsDisabled) {
                            Label("Disable ads", systemImage: "nosign")
                        }
                        .tint(Palette.fill)
                        .onChange(of: adsDisabled) { _, value in
                            Task { await Engine.setAdsDisabled(value) }
                        }
                    } footer: {
                        Text("Deezer Free is ad-supported. Reporting your plays — like the official app — credits artists and drives the ads. Disabling this removes ads but stops reporting your plays, which denies artists their play count and breaks Deezer's terms of use. Use at your own risk.")
                    }
                }

                Section {
                    // The setter, not onChange, arms the timer: syncSleep()
                    // also writes sleepOption, and that must not restart a
                    // running countdown.
                    Picker("Sleep Timer", selection: Binding(
                        get: { sleepOption },
                        set: { sleepOption = $0; applySleep($0) }
                    )) {
                        ForEach(SleepOption.allCases) { option in
                            Text(option.label).tag(option)
                        }
                    }
                } header: {
                    Text("Sleep Timer")
                } footer: {
                    Text("Pause playback after a set time (with a gentle fade-out) or when the current track ends.")
                }

                Section {
                    Toggle("OpenDeezer Connect", isOn: $hosts.connectHostEnabled).tint(Palette.fill)
                        .onChange(of: hosts.connectHostEnabled) { _, _ in
                            Task { await refreshConnect() }
                        }
                    if hosts.connectHostEnabled, let info = connectInfo, info.enabled {
                        HStack {
                            Label("Discoverable as", systemImage: "dot.radiowaves.left.and.right")
                                .foregroundStyle(.secondary)
                            Spacer()
                            Text(info.name.isEmpty ? info.addr : info.name)
                                .font(.footnote)
                                .foregroundStyle(.secondary)
                                .textSelection(.enabled)
                        }
                        Text(info.addr)
                            .font(.caption.monospaced())
                            .foregroundStyle(.secondary)
                            .textSelection(.enabled)
                    }
                    Toggle(isOn: Binding(get: { requirePairing }, set: { setRequirePairing($0) })) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text("Require pairing")
                            Text("Other devices need the 6-digit code from the phone remote before they can control this one. A pairing lasts 12 hours and ends when this app restarts.")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                    }
                    .tint(Palette.fill)
                } header: {
                    Text("OpenDeezer Connect")
                } footer: {
                    Text("Let your other OpenDeezer devices (same Deezer account) find this iPhone and control its playback over the local network.")
                }

                Section {
                    Toggle("Phone Remote", isOn: $hosts.phoneRemoteEnabled).tint(Palette.fill)
                        .onChange(of: hosts.phoneRemoteEnabled) { _, _ in
                            Task { await refreshRemote() }
                        }
                    if hosts.phoneRemoteEnabled, let info = remoteInfo, info.enabled {
                        VStack(spacing: 10) {
                            if let qrImage {
                                Image(uiImage: qrImage)
                                    .interpolation(.none)
                                    .resizable()
                                    .frame(width: 160, height: 160)
                                    .accessibilityHidden(true)
                            }
                            Text(info.code)
                                .font(.title3.monospaced().weight(.bold))
                            if let code = info.connectCode, !code.isEmpty {
                                Text("Code for other devices: \(code)").monospacedDigit()
                            }
                            Text(info.url)
                                .font(.caption)
                                .foregroundStyle(.secondary)
                                .textSelection(.enabled)
                        }
                        .frame(maxWidth: .infinity)
                        .padding(.vertical, 8)
                    }
                } header: {
                    Text("Phone Remote")
                } footer: {
                    Text("Control playback from a browser on the same network — scan the QR or open the URL.")
                }

                Section {
                    Button {
                        Task { await updates.checkNow() }
                    } label: {
                        HStack {
                            Text("Check for Updates")
                            Spacer()
                            if updates.isChecking {
                                ProgressView()
                            } else if let info = updates.info {
                                Text(info.hasUpdate ? String(localized: "\(info.latest) available") : String(localized: "Up to date"))
                                    .foregroundStyle(.secondary)
                            }
                        }
                    }
                    if let info = updates.info, info.hasUpdate {
                        Button("Download \(info.latest)") {
                            if let url = URL(string: info.url) { UIApplication.shared.open(url) }
                        }
                    }
                }

                Section {
                    Button("Log Out", role: .destructive) {
                        listening.close()
                        session.logout()
                        dismiss()
                    }
                }
            }
            .navigationTitle("Settings")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .topBarTrailing) {
                    Button("Done") { listening.close(); dismiss() }
                }
            }
            // Popping Equalizer or recommendations restores the same view identity.
            // Pair each disappearance with a new read, even for the same listener.
            .onAppear {
                settingsVisible = true
                listening.open(session)
                contentFilter.open(session: session)
            }
            .onChange(of: session.listenerEpoch) { _, _ in
                if settingsVisible {
                    listening.open(session)
                    contentFilter.open(session: session)
                }
            }
            .onDisappear {
                settingsVisible = false
                contentFilter.close()
                listening.close()
            }
            .task {
                syncSleep()
                autoplay = Engine.autoplay()
                mediaCacheMB = await Engine.mediaCacheMB()
                if !isPremium {
                    adsDisabled = await Engine.adsDisabled()
                }
                requirePairing = await Engine.requirePairing()
                await refreshRemote()
                await refreshConnect()
            }
        }
    }

    /// Saves the pairing requirement (it applies live). When the engine can't
    /// save it, the switch goes back to what is actually in effect.
    private func setRequirePairing(_ on: Bool) {
        requirePairing = on
        Task {
            if !(await Engine.setRequirePairing(on)) {
                requirePairing = await Engine.requirePairing()
            }
        }
    }

    /// Arm or cancel the engine's sleep timer for the chosen preset.
    private func applySleep(_ option: SleepOption) {
        switch option {
        case .off: Engine.cancelSleepTimer()
        case .endOfTrack: Engine.setSleepTimer(minutes: 0, endOfTrack: true)
        default: Engine.setSleepTimer(minutes: option.rawValue, endOfTrack: false)
        }
    }

    /// Reflect the engine's current sleep state in the picker when Settings
    /// opens. The engine reports only the time left, so a running minutes timer
    /// shows as the shortest preset that covers it. Showing "Off" there would
    /// leave no way to cancel it, since picking "Off" again changes nothing.
    private func syncSleep() {
        if Engine.sleepEndOfTrack() {
            sleepOption = .endOfTrack
        } else if !Engine.sleepActive() {
            sleepOption = .off
        } else {
            switch Engine.sleepRemainingMS() / 60_000 {
            case ..<15: sleepOption = .min15
            case ..<30: sleepOption = .min30
            case ..<45: sleepOption = .min45
            default: sleepOption = .min60
            }
        }
    }

    private func refreshRemote() async {
        let info = await Engine.webRemoteInfo()
        remoteInfo = info
        if let data = await Engine.webRemoteQRPNG(), let image = UIImage(data: data) {
            qrImage = image
        } else {
            qrImage = nil
        }
    }

    private func refreshConnect() async {
        connectInfo = await Engine.connectHostInfo()
    }

    /// Stream-cache presets, plus the persisted value if it isn't one of them
    /// (e.g. set from another OpenDeezer client) so the Picker can show it.
    private var cacheOptions: [Int] {
        var opts = [0, 128, 256, 512, 1024, 2048]
        if !opts.contains(mediaCacheMB) {
            opts.append(mediaCacheMB)
            opts.sort()
        }
        return opts
    }

    private func qualityPicker(_ label: LocalizedStringKey, selection: Binding<Int>) -> some View {
        Picker(label, selection: Binding(get: { selection.wrappedValue }, set: { level in
            if canUseQuality(level) { selection.wrappedValue = level }
        })) {
            ForEach(qualities, id: \.0) { level, name, detail in
                (Text(name) + Text(verbatim: " · " + detail))
                    .tag(level)
                    .disabled(!canUseQuality(level))
            }
        }
    }

    private func canUseQuality(_ level: Int) -> Bool {
        guard let account = session.account else { return true }
        switch level {
        case 0: return true
        case 1: return account.canHq
        case 2: return account.canHifi
        default: return false
        }
    }
}

/// Keep the account scope and any status visible at accessibility text sizes.
@MainActor
private struct AIContentSection: View {
    @ObservedObject var model: AIContentSetting

    var body: some View {
        let displayed = model.revision
        if model.state != .inactive {
            Section {
                switch model.state {
                case .confirmed(let enabled), .different(let enabled):
                    Toggle("Filter AI-generated content", isOn: Binding(
                        get: { enabled }, set: { model.change(to: $0, from: displayed) }))
                        .tint(Palette.fill)
                case .loading, .saving:
                    HStack {
                        Text("Filter AI-generated content")
                        Spacer()
                        ProgressView()
                            .accessibilityLabel(model.state == .saving ? Text("Saving…") : Text("Loading filter setting…"))
                    }
                default:
                    Text("Filter AI-generated content")
                    Button("Refresh") { model.refresh(from: displayed) }
                }
            } footer: {
                VStack(alignment: .leading, spacing: 5) {
                    Text("This filter applies to your Deezer account.")
                    switch model.state {
                    case .different:
                        Text("Deezer returned a different setting. The switch shows the current value.")
                    case .unavailable:
                        Text("Couldn’t load the filter setting.")
                    case .rejected:
                        Text("Deezer rejected this change. Refresh to check the setting.")
                    case .unconfirmed:
                        Text("The change may have gone through. Refresh to check the setting.")
                    default: EmptyView()
                    }
                }
            }
        }
    }
}

private struct ListenerSettings: View {
    @EnvironmentObject private var session: SessionStore
    @State private var profiles: [Engine.Listener] = []
    @State private var songs: [Engine.CachedSong] = []
    @State private var hasSaved = false
    @State private var failed = false
    @State private var busy = false
    @State private var confirming = false

    var body: some View {
        Section {
            if hasSaved {
                Button("Resume playback") {
                    guard let listener = session.listenerOnScreen else { return }
                    perform {
                        let ok = await PlayerController.shared.resumeSavedPlayback(listener)
                        if ok { hasSaved = false }
                        return ok
                    }
                }
                .accessibilityLabel(Text("Resume playback"))
            }
            if !profiles.isEmpty {
                Menu("Family profiles") {
                    ForEach(profiles, id: \.userId) { profile in
                        Button {
                            perform { await session.selectListener(profile.userId) != .failed }
                        } label: {
                            let name = profile.name + (profile.isKid ? " · " + String(localized: "Kids") : "")
                            if profile.current {
                                Label(name, systemImage: "checkmark")
                            } else {
                                Text(name)
                            }
                        }
                        .disabled(profile.current || !PlayerController.shared.connectedDeviceAddr.isEmpty)
                    }
                }
            }
            if !songs.isEmpty {
                DisclosureGroup("Cached tracks") {
                    ForEach(songs) { song in
                        let title = song.title.isEmpty ? song.id : song.title + " · " + song.artist
                        HStack {
                            Text(title)
                            Spacer()
                            Button("Remove", role: .destructive) {
                                remove(song.id)
                            }
                            .buttonStyle(.borderless)
                            .accessibilityLabel(Text("Remove") + Text(" " + title))
                        }
                    }
                    Button("Clear cache", role: .destructive) { confirming = true }
                        .confirmationDialog("Clear cache", isPresented: $confirming) {
                            Button("Clear cache", role: .destructive) { remove(nil) }
                        } message: {
                            Text("Cached tracks and offline collections will be deleted for every profile on this device.")
                        }
                }
            }
        }
        .disabled(busy)
        .alert("Try again later.", isPresented: $failed) {
            Button("Done", role: .cancel) {}
        }
        .task {
            hasSaved = await Engine.savedPlayback() != nil
            songs = await Engine.cachedSongs()
            profiles = await Engine.listeners()
        }
    }

    private func perform(_ action: @escaping @MainActor () async -> Bool) {
        busy = true
        Task { @MainActor in
            failed = !(await action())
            busy = false
        }
    }

    private func remove(_ id: String?) {
        perform {
            let removed = await Engine.removeCache(id)
            songs = await Engine.cachedSongs()
            await DownloadStore.shared.refreshOfflineIDs()
            return removed
        }
    }
}
