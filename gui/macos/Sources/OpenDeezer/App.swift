import SwiftUI
import AppKit

@main
struct OpenDeezerApp: App {
    @StateObject private var app = AppState()

    var body: some Scene {
        WindowGroup("OpenDeezer") {
            RootView()
                .environmentObject(app)
                .frame(minWidth: 940, minHeight: 600)
                .tint(DZ.fill)
                .onAppear { app.start(); PlaybackKeys.install() }
        }
        .windowStyle(.titleBar)
        .windowToolbarStyle(.unified)
        .commands {
            // Replace the default "About OpenDeezer" panel with our credits.
            CommandGroup(replacing: .appInfo) {
                Button(L("About OpenDeezer")) { app.showCredits = true }
            }
            // Re-open the existing Deezer login flow on demand so an already
            // signed-in user can re-authenticate or switch accounts. Reuses the
            // web-login + manual-ARL sheet (beginWebLogin → DeezerLoginSheet),
            // which runs DZInit and refreshes the session on success.
            CommandGroup(after: .appSettings) {
                Button(L("Log in / Switch account…")) { app.beginWebLogin() }
                Button(L("Sign Out…")) { app.confirmSignOut() }
                    .disabled(!app.loggedIn)
            }
            // Match the platform-standard Find command: reveal Search and move
            // keyboard focus into its field even when Search is already open.
            CommandGroup(after: .textEditing) {
                Button(L("Search")) {
                    app.section = .search
                    app.searchFocusRequest &+= 1
                }
                .keyboardShortcut("f", modifiers: .command)
                .disabled(!app.loggedIn)
            }
            CommandGroup(before: .toolbar) {
                Button(L("Back")) { app.goBack() }
                    .keyboardShortcut("[", modifiers: .command)
                    .disabled(app.path.isEmpty)
                Divider()
            }
            PlaybackCommands(app: app)
        }

        Settings { // ⌘, and its menu item come with it
            SettingsView()
                .environmentObject(app)
                .tint(DZ.fill)
        }
    }
}

struct RootView: View {
    @EnvironmentObject var app: AppState

    var body: some View {
        Group {
            if app.loggedIn {
                // Not `.inspector`: beside a sidebar it asks for about 1200 points and,
                // in a narrower window, pushes the sidebar out of it. Not inside the
                // detail column either: a page opened there replaces all of it.
                HStack(spacing: 0) {
                    NavigationSplitView {
                        Sidebar()
                    } detail: {
                        DetailView()
                    }
                    if app.panel != nil {
                        Divider()
                        SidePanelView().frame(width: 290)
                    }
                }
                .alert(L("The queue ended"), isPresented: Binding(
                    get: { app.autoplayAsk },
                    set: { if !$0 { app.declineAutoplay() } }
                )) {
                    Button(L("Play")) { app.acceptAutoplay() }
                    Button(L("Not now")) { app.declineAutoplay() }
                } message: {
                    Text(L("Play similar tracks?"))
                }
            } else if app.noInternet {
                // Launch login failed because the network is down (not a bad ARL):
                // offer a retry instead of the login gate's "expired ARL" message.
                NoInternetView()
            } else {
                LoginGate()
            }
        }
        .background(DZ.windowBG)
        // Update-available notice: small, dismissible, never blocks the UI
        // underneath it. Shown only when checkForUpdates() found a newer release.
        .overlay(alignment: .top) {
            if app.showUpdateBanner, let info = app.updateInfo {
                UpdateBanner(info: info)
                    .transition(.move(edge: .top).combined(with: .opacity))
            }
        }
        .animation(.easeOut(duration: 0.2), value: app.showUpdateBanner)
        .sheet(isPresented: $app.showLoginWeb) { DeezerLoginSheet() }
        .sheet(isPresented: $app.showCredits) { CreditsView() }
        .sheet(item: $app.flowChange) { FlowChangeSheet(change: $0) }
        .sheet(isPresented: $app.flowOptions) {
            if let page = app.flowPage { FlowReview(page: page) }
        }
        .sheet(item: $app.recommendations) { RecommendationSheet(model: $0) }
        .sheet(item: app.exportBinding) { ExportSheet(draft: $0, model: $0.session) }
        .sheet(item: app.moveBinding) { PlaylistMoveSheet(move: $0) }
        .sheet(item: app.playlistPickerBinding) { AddToPlaylistSheet(picker: $0) }
        .sheet(item: $app.songSheet) { SongDetailsSheet(track: $0) }
        .sheet(isPresented: $app.showDevicePicker) { DevicePickerView() }
        .sheet(isPresented: $app.showProfiles) { ProfilePickerSheet() }
        .alert(app.noticeTitle ?? "", isPresented: Binding(
            get: { app.noticeTitle != nil },
            set: { if !$0 { app.noticeTitle = nil } }
        )) {
            Button(L("Done")) { app.noticeTitle = nil }
        } message: {
            Text(app.noticeBody)
        }
    }
}

// UpdateBanner — the non-intrusive "new version available" notice surfaced by
// AppState.checkForUpdates() on launch. "Later" just dismisses it for this
// session; "Download" opens the GitHub release page (no auto-download/install).
struct UpdateBanner: View {
    @EnvironmentObject var app: AppState
    let info: UpdateInfo
    @State private var showNotes = false

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 10) {
                Image(systemName: "arrow.down.circle.fill")
                    .font(.system(size: 15)).foregroundStyle(DZ.accent)
                Text(Lf("OpenDeezer %@ is available", info.latest))
                    .font(.system(size: 13, weight: .semibold)).foregroundStyle(DZ.textPri)
                Spacer()
                if !info.notes.isEmpty {
                    Button(showNotes ? L("Hide notes") : L("Release notes")) {
                        withAnimation { showNotes.toggle() }
                    }
                    .buttonStyle(.plain).font(.caption).foregroundStyle(DZ.textSec)
                }
                Button(L("Download")) { app.openUpdateURL() }
                    .buttonStyle(.glassProminent).tint(DZ.fill).controlSize(.small)
                Button(L("Later")) { app.dismissUpdateBanner() }
                    .buttonStyle(.plain).font(.caption).foregroundStyle(DZ.textSec)
            }
            if showNotes {
                ScrollView {
                    Text(info.notes).font(.caption).foregroundStyle(DZ.textSec)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                .frame(maxHeight: 120)
            }
        }
        .padding(12)
        .frame(maxWidth: 520)
        .glassEffect(.regular, in: RoundedRectangle(cornerRadius: 14))
        .shadow(radius: 12, y: 4)
        .padding(.top, 8)
    }
}

// DownloadToast shows offline saves and storage notices. Tap to dismiss.
struct DownloadToast: View {
    @EnvironmentObject var app: AppState
    let message: String

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: "arrow.down.circle.fill")
                .font(.system(size: 14)).foregroundStyle(DZ.accent)
            Text(message)
                .font(.system(size: 12, weight: .medium)).foregroundStyle(DZ.textPri)
                .lineLimit(2)
        }
        .padding(.horizontal, 14).padding(.vertical, 10)
        .frame(maxWidth: 420)
        .glassEffect(.regular, in: Capsule())
        .shadow(radius: 10, y: 3)
        .contentShape(Capsule())
        .rowButton { app.dismissDownloadStatus() }
        .onChange(of: message, initial: true) {
            AccessibilityNotification.Announcement(message).post()
        }
    }
}

struct LoginGate: View {
    @EnvironmentObject var app: AppState
    @State private var showManual = false

    var body: some View {
        VStack(spacing: 16) {
            Image(nsImage: NSApp.applicationIconImage)
                .resizable().frame(width: 96, height: 96)
                .accessibilityHidden(true)
            Text("OpenDeezer").font(.system(size: 34, weight: .bold)).foregroundStyle(DZ.textPri)

            if app.busy {
                ProgressView(L("Logging in…")).tint(DZ.fill)
            } else {
                // Primary: open the embedded Deezer login webview. The arl cookie
                // is captured automatically once the user signs in.
                Button { app.beginWebLogin() } label: {
                    Label(L("Log in with Deezer"), systemImage: "person.crop.circle")
                        .frame(maxWidth: 260)
                }
                .buttonStyle(.glassProminent).tint(DZ.fill).controlSize(.large)

                // Fallback: paste an ARL by hand.
                Button(showManual ? L("Hide manual ARL") : L("Enter ARL manually")) {
                    withAnimation { showManual.toggle() }
                }
                .buttonStyle(.plain).font(.callout).foregroundStyle(DZ.textSec)

                if showManual {
                    VStack(spacing: 8) {
                        SecureField(L("Paste your ARL cookie"), text: $app.manualARL)
                            .textFieldStyle(.roundedBorder).frame(maxWidth: 320)
                            .onSubmit { app.loginWithManualARL() }
                        Button(L("Sign in")) { app.loginWithManualARL() }
                            .buttonStyle(.glass)
                            .disabled(app.manualARL.trimmingCharacters(in: .whitespaces).isEmpty)
                    }
                    .transition(.opacity)
                }

                if let e = app.loginError {
                    Label {
                        Text(e).foregroundStyle(DZ.textPri)
                    } icon: {
                        Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(.red)
                    }
                    .multilineTextAlignment(.center).frame(maxWidth: 400)
                }
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(DZ.windowBG)
    }
}

// NoInternetView — shown when the launch login fails because the network is
// unreachable (DZLoginErrorKind == 2), not because the ARL is bad. It offers a
// Retry that re-runs the launch login: a successful login opens the app, a
// repeat network failure keeps this screen, and a genuine auth failure drops to
// the login gate.
struct NoInternetView: View {
    @State private var showLists = false
    @EnvironmentObject var app: AppState

    var body: some View {
        VStack(spacing: 18) {
            Image(systemName: "wifi.slash")
                .font(.system(size: 52)).foregroundStyle(DZ.textSec)
                .accessibilityHidden(true)
            Text("OpenDeezer").font(.system(size: 22, weight: .bold)).foregroundStyle(DZ.textPri)

            Text(L("No Internet Connection"))
                .font(.system(size: 26, weight: .bold)).foregroundStyle(DZ.textPri)
                .multilineTextAlignment(.center)

            Text(L("Check your connection and try again."))
                .font(.title3).foregroundStyle(DZ.textSec)
                .multilineTextAlignment(.center)
                .frame(maxWidth: 460)

            // Retry re-runs the launch login (app.busy reflects the in-flight
            // attempt, so the button shows a spinner and disables meanwhile).
            Button { app.retryLogin() } label: {
                if app.busy {
                    ProgressView().controlSize(.small).tint(.white)
                } else {
                    Label(L("Retry"), systemImage: "arrow.clockwise").frame(minWidth: 140)
                }
            }
            .buttonStyle(.glassProminent).tint(DZ.fill).controlSize(.large)
            .disabled(app.busy)
            .padding(.top, 6)

            if !app.savedOwner.isEmpty {
                Button { showLists = true } label: {
                    Label(L("Offline collections"), systemImage: "arrow.down.circle")
                }
                .disabled(app.busy)
                .sheet(isPresented: $showLists) {
                    VStack(alignment: .trailing) {
                        HStack {
                            if app.current != nil {
                                Button { app.togglePause() } label: {
                                    Image(systemName: app.state == .playing ? "pause.fill" : "play.fill")
                                }
                                .disabled(app.state != .playing && app.state != .paused)
                                .help(app.state == .playing ? L("Pause") : L("Play"))
                                .accessibilityLabel(app.state == .playing ? L("Pause") : L("Play"))
                                Text(app.current?.name ?? "").lineLimit(1)
                            }
                            Spacer()
                            Button(L("Close")) { showLists = false }.keyboardShortcut(.cancelAction)
                        }
                        SavedListsView(owner: app.savedOwner).id(app.savedOwner)
                    }
                    .padding().frame(minWidth: 520, minHeight: 420)
                }
            }
            // Offline start with songs in the media cache: they play from here.
            if !app.offlineTracks.isEmpty {
                OfflineCachedTracks()
                    .padding(.top, 10)
            }
        }
        .padding(40)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(DZ.windowBG)
    }
}

// OfflineCachedTracks — the songs the media cache holds, listed under the
// No-Internet screen when the engine started without a network. A row plays its
// song and carries on through the ones after it, on the same play queue the
// rest of the app uses; the one button pauses and resumes. Nothing else of the
// app is reachable until a Retry logs in.
private struct OfflineCachedTracks: View {
    @EnvironmentObject var app: AppState

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 10) {
                VStack(alignment: .leading, spacing: 4) {
                    Label(L("Cached tracks"), systemImage: "arrow.down.circle")
                        .font(.system(size: 13, weight: .semibold)).foregroundStyle(DZ.textPri)
                        .accessibilityAddTraits(.isHeader)
                    Text(L("These songs are kept on this device and play without a connection."))
                        .font(.caption).foregroundStyle(DZ.textSec)
                        .fixedSize(horizontal: false, vertical: true)
                }
                Spacer(minLength: 8)
                if app.current != nil {
                    Button { app.togglePause() } label: {
                        Image(systemName: app.state == .playing ? "pause.fill" : "play.fill")
                            .font(.system(size: 13, weight: .bold))
                            .foregroundStyle(.white)
                            .frame(width: 30, height: 30)
                            .glassEffect(.regular.tint(DZ.fill).interactive(), in: Circle())
                    }
                    .buttonStyle(.plain)
                    .disabled(app.state != .playing && app.state != .paused)
                    .help(app.state == .playing ? L("Pause") : L("Play"))
                    .accessibilityLabel(app.state == .playing ? L("Pause") : L("Play"))
                }
            }

            // As tall as its rows up to six, then it scrolls; a short window
            // shrinks it instead of pushing Retry off screen.
            ScrollView {
                LazyVStack(spacing: 0) {
                    ForEach(Array(app.offlineTracks.enumerated()), id: \.element.id) { idx, t in
                        row(idx, t)
                    }
                }
            }
            .frame(maxHeight: Self.rowHeight * CGFloat(min(app.offlineTracks.count, 6)))
        }
        .padding(16)
        .frame(maxWidth: 460)
        .glassEffect(.regular, in: RoundedRectangle(cornerRadius: 14))
    }

    private func row(_ idx: Int, _ t: Track) -> some View {
        let isCurrent = app.current?.id == t.id
        return Button { app.play(t, in: app.offlineTracks, at: idx) } label: {
            HStack(spacing: 8) {
                Image(systemName: isCurrent ? "waveform" : "play.fill")
                    .font(.system(size: 10))
                    .foregroundStyle(isCurrent ? DZ.accent : DZ.textSec)
                    .frame(width: 16)
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 1) {
                    Text(t.name)
                        .font(.system(size: 12, weight: isCurrent ? .semibold : .regular))
                        .foregroundStyle(isCurrent ? DZ.accent : DZ.textPri).lineLimit(1)
                    if !t.artistLine.isEmpty {
                        Text(t.artistLine).font(.caption2).foregroundStyle(DZ.textSec).lineLimit(1)
                    }
                }
                Spacer(minLength: 8)
                if t.durationMs > 0 {
                    Text(t.durationText)
                        .font(.caption).monospacedDigit().foregroundStyle(DZ.textSec)
                }
            }
            .frame(height: Self.rowHeight)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
    }

    private static let rowHeight: CGFloat = 36
}

// ExplicitBadge — a small boxed "E" tag drawn before a track title when the
// track carries explicit content (Track.explicit).
struct ExplicitBadge: View {
    var body: some View {
        Text("E")
            .font(.system(size: 11, weight: .bold))
            .foregroundStyle(DZ.textPri)
            .frame(width: 16, height: 16)
            .overlay(RoundedRectangle(cornerRadius: 3).strokeBorder(DZ.textSec))
            .accessibilityLabel(L("Explicit"))
    }
}

// MARK: - Sidebar

struct Sidebar: View {
    @EnvironmentObject var app: AppState

    var body: some View {
        List(selection: Binding(
            get: { app.section },
            set: { sel in
                app.section = sel
                switch sel {
                case .home: app.loadHome()
                case .liked: app.loadFavorites()
                case .playlists: app.loadPlaylists()
                case .charts: app.loadCharts()
                case .flow: app.loadFlow()
                case .history: app.loadHistory()
                case .search, .explore, .podcasts, .savedLists, .downloads: break
                }
            })) {
            SidebarLabel(.home, "house.fill")
            SidebarLabel(.search, "magnifyingglass")

            SwiftUI.Section(L("Library")) {
                SidebarLabel(.flow, "infinity")
                SidebarLabel(.liked, "heart.fill")
                SidebarLabel(.downloads, "arrow.down.to.line")
                SidebarLabel(.savedLists, "arrow.down.circle")
                SidebarLabel(.playlists, "music.note.list")
                SidebarLabel(.charts, "chart.bar.fill")
                SidebarLabel(.explore, "square.grid.2x2.fill")
                SidebarLabel(.history, "clock.arrow.circlepath")
                SidebarLabel(.podcasts, "mic.fill")
            }
        }
        .listStyle(.sidebar)
        .safeAreaInset(edge: .bottom, spacing: 0) { AccountRow(userID: app.userID) }
        .navigationSplitViewColumnWidth(min: 210, ideal: 234, max: 280)
    }
}

// The system draws the row, so that it stays readable when it is selected.
struct SidebarLabel: View {
    let section: Section
    let symbol: String
    init(_ section: Section, _ symbol: String) { self.section = section; self.symbol = symbol }

    var body: some View {
        Label(section.title, systemImage: symbol).tag(section)
    }
}

struct ProfilePickerSheet: View {
    @EnvironmentObject var app: AppState

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text(L("Who's listening?"))
                .font(.system(size: 22, weight: .bold))
                .foregroundStyle(DZ.textPri)
                .accessibilityAddTraits(.isHeader)
            if app.profilesLoading {
                ProgressView().controlSize(.regular).tint(DZ.fill)
            } else if !app.profiles.isEmpty {
                ForEach(app.profiles) { p in
                    Button { app.switchProfile(p.userId) } label: {
                        HStack(spacing: 10) {
                            VStack(alignment: .leading, spacing: 2) {
                                Text(p.name.isEmpty ? p.userId : p.name)
                                    .font(.system(size: 14, weight: .medium))
                                    .foregroundStyle(DZ.textPri)
                                HStack(spacing: 6) {
                                    if p.current { Text(L("Current")) }
                                    if p.isKid { Text(L("Kids")) }
                                    if p.isAdmin { Text(L("Admin")) }
                                }
                                .font(.caption).foregroundStyle(DZ.textSec)
                            }
                            Spacer()
                            if p.current {
                                Image(systemName: "checkmark").foregroundStyle(DZ.accent)
                            }
                        }
                    }
                    .buttonStyle(.plain)
                    .disabled(app.busy || p.current)
                    .accessibilityLabel(profileLabel(p))
                }
            }
            HStack {
                Spacer()
                Button(L("Done")) { app.showProfiles = false }
                    .buttonStyle(.glassProminent).tint(DZ.fill)
                    .keyboardShortcut(.cancelAction)
            }
        }
        .padding(24)
        .frame(width: 360)
        .background(DZ.windowBG)
    }

    private func profileLabel(_ p: FamilyProfile) -> String {
        var parts = [p.name.isEmpty ? p.userId : p.name]
        if p.isKid { parts.append(L("Kids")) }
        if p.isAdmin { parts.append(L("Admin")) }
        if p.current { parts.append(L("Current")) }
        return parts.joined(separator: ", ")
    }
}

struct AccountRow: View {
    @EnvironmentObject var app: AppState
    let userID: String

    private var accountName: String {
        if let a = app.account, !a.name.isEmpty { return a.name }
        return "OpenDeezer"
    }
    private var accountSubtitle: String {
        if let a = app.account, !a.offer.isEmpty { return a.offer }
        return userID.isEmpty ? "—" : Lf("user %@", userID)
    }

    var body: some View {
        VStack(spacing: 0) {
            Divider()
            menu.padding(.horizontal, 14).padding(.vertical, 10)
        }
    }

    private var menu: some View {
        Menu {
            Button(L("Switch profile…")) { app.loadProfiles() }
            Button(L("Log in / Switch account…")) { app.beginWebLogin() }
            Button(L("Sign Out…")) { app.confirmSignOut() }
            Divider()
            SettingsLink { Text(L("Settings…")) }
            Button(L("About OpenDeezer")) { app.showCredits = true }
        } label: {
            HStack(spacing: 10) {
                Image(systemName: "person.crop.circle.fill")
                    .font(.system(size: 26)).foregroundStyle(DZ.accent)
                VStack(alignment: .leading, spacing: 1) {
                    Text(accountName).fontWeight(.medium).lineLimit(1)
                    Text(accountSubtitle)
                        .font(.subheadline).foregroundStyle(DZ.textSec).lineLimit(1)
                    // Free accounts stream full-length at standard quality (128 kbps);
                    // a subtle note explains the quality cap (HiFi/HQ need Premium).
                    if app.loggedIn && !app.isPremium {
                        Text(L("Free account · standard quality (128 kbps)"))
                            .font(.subheadline).foregroundStyle(DZ.textSec)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                Spacer(minLength: 4)
                Image(systemName: "chevron.up.chevron.down")
                    .font(.system(size: 11)).foregroundStyle(DZ.textSec)
            }
            .contentShape(Rectangle())
            .accessibilityElement(children: .ignore) // one menu, not one per text
        }
        .menuStyle(.button)
        .buttonStyle(.plain)
        .menuIndicator(.hidden)
        .accessibilityLabel(L("Account"))
        .accessibilityValue("\(accountName), \(accountSubtitle)")
    }
}

// CreditsView — the About sheet, crediting the author like the TUI.
struct CreditsView: View {
    @EnvironmentObject var app: AppState

    private var version: String {
        (Bundle.main.infoDictionary?["CFBundleShortVersionString"] as? String) ?? "1.0.0"
    }

    var body: some View {
        VStack(spacing: 14) {
            Image(nsImage: NSApp.applicationIconImage)
                .resizable().frame(width: 80, height: 80)
                .accessibilityHidden(true)
            Text("OpenDeezer").font(.system(size: 26, weight: .bold)).foregroundStyle(DZ.textPri)
            Text(Lf("v%@ · An open source reimplementation of Deezer", version))
                .font(.callout).foregroundStyle(DZ.textSec)
            Text(L("by Cycl0o0")).font(.body).foregroundStyle(DZ.accent)

            if app.loggedIn {
                Text(Lf("Signed in as %@", app.accountLabel))
                    .font(.caption).foregroundStyle(DZ.textSec)
            }

            Divider().frame(width: 240)

            VStack(spacing: 4) {
                Text(L("Built with SwiftUI + a Go engine")).foregroundStyle(DZ.textPri)
                Text("go-mp3 + oto · x/crypto/blowfish").foregroundStyle(DZ.textSec)
                Text(L("Audio decrypted + decoded locally — your ARL never leaves your machine."))
                    .foregroundStyle(DZ.textSec).multilineTextAlignment(.center)
                Text(L("AGPL-3.0 · Not affiliated with Deezer.")).foregroundStyle(DZ.textSec)
            }
            .font(.caption).frame(maxWidth: 320)

            // Manual update check — same engine call as the silent launch check,
            // but always reports a result here (including "up to date").
            VStack(spacing: 6) {
                Button {
                    app.checkForUpdates(manual: true)
                } label: {
                    Label(app.checkingUpdate ? L("Checking…") : L("Check for Updates"),
                          systemImage: "arrow.triangle.2.circlepath")
                }
                .buttonStyle(.glass)
                .disabled(app.checkingUpdate)

                if let status = app.updateCheckStatus {
                    Text(status).font(.caption).foregroundStyle(DZ.textSec)
                }
                if let info = app.updateInfo, info.hasUpdate {
                    Button(Lf("Download v%@", info.latest)) { app.openUpdateURL() }
                        .buttonStyle(.plain).font(.caption).foregroundStyle(DZ.accent)
                }
            }
            .padding(.top, 2)

            Button(L("Done")) { app.showCredits = false }
                .buttonStyle(.glassProminent).tint(DZ.fill).controlSize(.large)
                .keyboardShortcut(.cancelAction)
                .padding(.top, 4)
        }
        .padding(28)
        .frame(width: 420)
        .background(DZ.windowBG)
    }
}

// MARK: - Detail routing

struct DetailView: View {
    @EnvironmentObject var app: AppState
    var body: some View {
        NavigationStack(path: $app.path) {
            root.modifier(PlayerOverlays())
                .navigationDestination(for: Page.self) {
                    PageView(page: $0).modifier(PlayerOverlays())
                }
        }
        .background(DZ.windowBG)
    }

    private var root: some View {
        Group {
            switch app.section {
            case .home:
                HomeView()
            case .downloads:
                if let session = app.exportSession {
                    DownloadsView(model: session).id(ObjectIdentifier(session))
                } else {
                    ProgressView()
                }
            case .savedLists:
                SavedListsView(owner: app.savedOwner).id(app.savedOwner)
            case .liked, .flow:
                TrackListScreen()
            case .charts:
                ChartsView()
            case .explore:
                ExploreView()
            case .playlists:
                if app.listFailed && app.playlists.isEmpty {
                    ListFailedNote { app.retryList() }
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                } else {
                    PlaylistGrid(playlists: app.playlists) { app.openPlaylist($0, owned: $0.canEdit == true) }
                }
            case .search:
                SearchView()
            case .podcasts:
                PodcastsView()
            case .history:
                RecentlyPlayedView()
            }
        }
        .navigationTitle(app.section.title) // or the last page's stays after Back
        .background(DZ.windowBG)
    }
}

// What floats over every page: the player bar, the download message, the spinner. Each
// page has its own, because in a split view an opened page replaces the whole column,
// with anything laid over the navigation stack.
private struct PlayerOverlays: ViewModifier {
    @EnvironmentObject var app: AppState

    func body(content: Content) -> some View {
        content
            .overlay { if app.busy { ProgressView().controlSize(.large).tint(DZ.fill) } }
            // Above the player bar. Goes away by itself; tap to dismiss early.
            .overlay(alignment: .bottom) {
                if let msg = app.downloadStatus {
                    DownloadToast(message: msg)
                        .padding(.bottom, 12)
                        .transition(.move(edge: .bottom).combined(with: .opacity))
                }
            }
            .animation(.easeOut(duration: 0.2), value: app.downloadStatus)
            // The lists scroll beneath the bar and stop above it, whatever its height.
            .safeAreaInset(edge: .bottom, spacing: 0) {
                PlayerBar().padding(.horizontal, 12).padding(.bottom, 12)
            }
    }
}

// MARK: - Hero + track list

struct ListFailedNote: View {
    let retry: () -> Void
    var body: some View {
        VStack(spacing: 8) {
            Text(L("Couldn't load this list"))
                .font(.system(size: 14)).foregroundStyle(DZ.textSec)
            Button(L("Retry"), action: retry)
                .buttonStyle(.glass)
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 28)
    }
}

struct TrackListScreen: View {
    @EnvironmentObject var app: AppState

    var body: some View {
        ScrollView {
            VStack(spacing: 0) {
                SectionHero()
                if app.listFailed {
                    ListFailedNote { app.retryList() }
                }
                if !app.listFailed || !app.tracks.isEmpty {
                    TrackTable(tracks: app.tracks, mix: app.flowPage)
                        .padding(.bottom, 24)
                }
            }
        }
        .scrollContentBackground(.hidden)
        .background(DZ.windowBG)
    }
}

// The hero of the lists that are sidebar sections: Liked Songs, Flow, Charts.
struct SectionHero: View {
    @EnvironmentObject var app: AppState

    var body: some View {
        HeroHeader(title: app.listTitle,
                   subtitle: app.listIsLiked ? Lp("%d songs", app.tracks.count) : app.listSubtitle,
                   artwork: app.listIsLiked ? "" : app.listArtwork, symbol: app.listHeroSymbol,
                   tracks: app.tracks, mix: app.flowPage,
                   saves: app.section == .liked
                       ? SavedSource(kind: "liked", id: "", title: L("Liked Songs"), cover: "") : nil)
    }
}

struct HeroHeader: View {
    @EnvironmentObject var app: AppState
    let title: String
    let subtitle: String
    let artwork: String   // empty: `symbol` on the accent color
    let symbol: String
    let tracks: [Track]
    var page: ListPage?   // an album or playlist can be downloaded
    var mix: FlowPage?
    var saves: SavedSource? // what "Save offline…" keeps, when it is not `page`

    var body: some View {
        ZStack(alignment: .bottomLeading) {
            // Ambient backdrop: the blurred artwork under a veil of the window
            // color, dense enough to keep the text readable on any cover.
            Group {
                if artwork.isEmpty {
                    DZ.fill.opacity(0.35)
                } else {
                    AsyncImage(url: URL(string: artwork)) { img in
                        img.resizable().scaledToFill()
                    } placeholder: { DZ.panelBG }
                    .blur(radius: 60)
                }
            }
            .overlay(LinearGradient(colors: [DZ.windowBG.opacity(0.55), DZ.windowBG],
                                    startPoint: .top, endPoint: .bottom))
            .frame(height: 280).clipped()
            // Let the ambient artwork bleed up under the Liquid Glass toolbar.
            .backgroundExtensionEffect()

            HStack(alignment: .bottom, spacing: 22) {
                heroArt
                VStack(alignment: .leading, spacing: 8) {
                    Text(title)
                        .font(.system(size: 34, weight: .bold)).foregroundStyle(DZ.textPri)
                        .lineLimit(2)
                    ViewThatFits(in: .horizontal) {
                        about
                        about.labelStyle(.iconOnly)
                    }
                    ViewThatFits(in: .horizontal) {
                        buttons
                        buttons.labelStyle(.iconOnly) // beside a side panel
                    }
                    .controlSize(.large)
                    .padding(.top, 4)
                }
                Spacer()
            }
            .padding(24)
        }
    }

    private var about: some View {
        HStack(spacing: 12) {
            Text(subtitle)
                .font(.title3).foregroundStyle(DZ.textPri.opacity(0.9))
            if let source = page?.offlineSource ?? saves {
                Button { app.reviewOffline(source, songs: tracks) } label: {
                    Label(L("Save offline…"), systemImage: "arrow.down.to.line")
                }
                .buttonStyle(.glass).controlSize(.small)
                .disabled(app.busy || !app.isPremium)
                .help(app.isPremium ? L("Save offline…") : L("Requires a paid Deezer plan"))
            }
        }
    }

    private var buttons: some View {
        HStack(spacing: 12) {
            Group {
                Button { app.playAll(tracks, of: mix) } label: {
                    Label(L("Play"), systemImage: "play.fill")
                }
                .buttonStyle(.glassProminent).tint(DZ.fill)
                Button { app.shuffleAll(tracks, of: mix) } label: {
                    Label(L("Shuffle"), systemImage: "shuffle")
                }
                .buttonStyle(.glass)
            }
            .disabled(tracks.isEmpty || (mix != nil && app.flowWorking))
            if let mix { FlowControls(page: mix) }
            // Download the whole album / playlist (premium-only, gated
            // like the single-track download). Shown only on a
            // downloadable list (album / playlist), not Liked / Flow.
            if let page, let kind = page.kind {
                Button { [session = app.exportSession] in app.downloadList(page, session: session) } label: {
                    Label(kind == .album ? L("Download album") : L("Download playlist"),
                          systemImage: "arrow.down.circle")
                }
                .buttonStyle(.glass)
                .disabled(!app.isPremium || page.id.isEmpty)
                .help(app.isPremium ? L("Download")
                                    : L("Requires a paid Deezer plan"))
                Menu {
                    LinkedPageItems(kind: kind == .album ? "album" : "playlist", id: page.id,
                                    title: page.title, artwork: page.artwork)
                } label: {
                    Label(L("More"), systemImage: "ellipsis")
                }
                .labelStyle(.iconOnly)
                .menuStyle(.button)
                .menuIndicator(.hidden)
                .buttonStyle(.glass)
                .help(L("More"))
                .disabled(page.id.isEmpty)
            }
        }
    }

    @ViewBuilder private var heroArt: some View {
        if artwork.isEmpty {
            RoundedRectangle(cornerRadius: 10)
                .fill(DZ.fill)
                .frame(width: 168, height: 168)
                .overlay(Image(systemName: symbol).font(.system(size: 56)).foregroundStyle(.white))
                .shadow(radius: 18, y: 8)
                .accessibilityHidden(true)
        } else {
            Artwork(url: artwork, size: 168, radius: 10)
                .shadow(radius: 18, y: 8)
        }
    }
}

struct TrackTable: View {
    @EnvironmentObject var app: AppState
    let tracks: [Track]
    var isAlbum = false
    var onMove: ((Int) -> Void)?
    var onRemove: ((Track) -> Void)?
    var mix: FlowPage?
    @State private var chosen: Int? // with the arrow keys
    @State private var showsAlbum = true // not when it would squeeze the titles

    var body: some View {
        LazyVStack(spacing: 0) {
            // column header
            HStack(spacing: 12) {
                Text("#").frame(width: 28, alignment: .center)
                Text(L("Title")).frame(maxWidth: .infinity, alignment: .leading)
                if showsAlbum {
                    Text(L("Album")).frame(maxWidth: .infinity, alignment: .leading)
                }
                Text(L("Time")).frame(width: 56, alignment: .trailing)
            }
            .font(.system(size: 11, weight: .semibold)).textCase(.uppercase)
            .foregroundStyle(DZ.textSec)
            .padding(.horizontal, 24).padding(.vertical, 6)
            Divider().overlay(DZ.hairline)

            ForEach(Array(tracks.enumerated()), id: \.offset) { idx, t in
                TrackRowView(index: idx, track: t,
                             isCurrent: app.current?.id == t.id, showsAlbum: showsAlbum,
                             isInItsAlbum: isAlbum, onMove: onMove, onRemove: onRemove, mix: mix) {
                    play(idx)
                }
                .chosenRow(chosen == idx)
                Divider().overlay(DZ.hairline).padding(.leading, 24)
            }
        }
        .onGeometryChange(for: Bool.self) { $0.size.width >= 520 } action: { showsAlbum = $0 }
        .modifier(RowKeys(count: tracks.count,
                          current: tracks.firstIndex { $0.id == app.current?.id }, chosen: $chosen,
                          open: play))
    }

    private func play(_ index: Int) {
        if mix != nil { app.playSelection(index) } else { app.play(tracks[index], in: tracks, at: index) }
    }
}

struct TrackRowView: View {
    @EnvironmentObject var app: AppState
    let index: Int
    let track: Track
    let isCurrent: Bool
    var showsAlbum = true
    var isInItsAlbum = false
    var onMove: ((Int) -> Void)?
    var onRemove: ((Track) -> Void)?
    var mix: FlowPage?
    let onPlay: () -> Void
    @State private var hover = false

    var body: some View {
        HStack(spacing: 12) {
            ZStack {
                if isCurrent {
                    Image(systemName: "waveform").foregroundStyle(DZ.accent)
                } else if hover {
                    Image(systemName: "play.fill").foregroundStyle(DZ.textPri)
                } else {
                    Text("\(index + 1)").foregroundStyle(DZ.textSec).monospacedDigit()
                }
            }
            .frame(width: 28)
            .accessibilityHidden(true)

            // Cover and title share one column, like the header above them.
            HStack(spacing: 12) {
                Artwork(url: track.artworkUrl, size: 36, radius: 4)
                VStack(alignment: .leading, spacing: 1) {
                    HStack(spacing: 5) {
                        if track.explicit { ExplicitBadge() }
                        Text(track.name).lineLimit(1)
                            .foregroundStyle(isCurrent ? DZ.accent : DZ.textPri)
                            .fontWeight(isCurrent ? .semibold : .regular)
                        if app.isOffline(track) { OfflineBadge() }
                    }
                    Text(track.artistLine).font(.caption).foregroundStyle(DZ.textSec).lineLimit(1)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)

            if showsAlbum {
                Text(track.albumName).foregroundStyle(DZ.textSec).lineLimit(1)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            Text(track.durationText).foregroundStyle(DZ.textSec).monospacedDigit()
                .frame(width: 56, alignment: .trailing)
        }
        .font(.system(size: 13))
        .padding(.horizontal, 24).padding(.vertical, 7)
        .background(isCurrent ? DZ.nowTint : (hover ? DZ.hover : .clear))
        .contentShape(Rectangle())
        .rowButton(isCurrent: isCurrent, action: onPlay)
        .onHover { h in withAnimation(.easeOut(duration: 0.12)) { hover = h } }
        .contextMenu {
            Button { onPlay() } label: { Label(L("Play"), systemImage: "play.fill") }
            if let mix {
                Button(L("Block from recommendations…")) {
                    app.flowChange = FlowChange(page: mix, track: track, block: true)
                }
                Button(L("Allow in recommendations…")) {
                    app.flowChange = FlowChange(page: mix, track: track, block: false)
                }
            }
            // Up-Next edits: splice after the playing row, or append to the end.
            Button { app.playNext(track) } label: {
                Label(L("Play next"), systemImage: "text.line.first.and.arrowtriangle.forward")
            }
            Button { app.addToQueue(track) } label: {
                Label(L("Add to queue"), systemImage: "text.append")
            }
            // Start a "song radio" mix seeded from this track (loads + plays it
            // through the same code path Flow uses).
            Button { app.startTrackRadio(track) } label: {
                Label(L("Start radio"), systemImage: "dot.radiowaves.left.and.right")
            }
            Divider()
            Button { app.toggleLike(track) } label: {
                Label(app.isLiked(track) ? L("Unlike") : L("Like"),
                      systemImage: app.isLiked(track) ? "heart.fill" : "heart")
            }
            Button { app.beginAddToPlaylist(track) } label: {
                Label(L("Add to Playlist…"), systemImage: "text.badge.plus")
            }
            if let onMove {
                Button { onMove(index) } label: {
                    Label(L("Move song…"), systemImage: "arrow.up.arrow.down")
                }
                .disabled(app.busy)
            }
            if let onRemove {
                Button(role: .destructive) { onRemove(track) } label: {
                    Label(L("Remove from playlist"), systemImage: "minus.circle")
                }
                .accessibilityLabel(L("Remove from playlist"))
            }
            // Downloads are premium-only. Disabled (not hidden) so free-plan
            // users see why via the help tooltip.
            Button { [session = app.exportSession] in app.download(track, session: session) } label: {
                Label(L("Download"), systemImage: "arrow.down.circle")
            }
            .disabled(!app.isPremium)
            .help(app.isPremium ? L("Download") : L("Requires a paid Deezer plan"))
            // Cache the track for zero-network playback (premium-only, same gate).
            Button { app.downloadForOffline(track) } label: {
                Label(L("Download for offline"), systemImage: "arrow.down.circle.dotted")
            }
            .disabled(!app.isPremium)
            .help(app.isPremium ? L("Download for offline") : L("Requires a paid Deezer plan"))
            if let aid = track.artists.first?.id {
                Button { app.openArtist(aid) } label: {
                    Label(L("Go to Artist"), systemImage: "music.mic")
                }
            }
            SongPlaceItems(track: track, isInItsAlbum: isInItsAlbum)
            Divider()
            deezerLinkMenuItems(kind: "track", id: track.id, app: app)
        }
    }
}

// MARK: - Library grid

struct PlaylistGrid: View {
    @EnvironmentObject var app: AppState
    let playlists: [Playlist]
    let onOpen: (Playlist) -> Void
    private let cols = [GridItem(.adaptive(minimum: 170, maximum: 200), spacing: 20)]

    var body: some View {
        ScrollView {
            HStack {
                Text(L("Playlists")).font(.system(size: 26, weight: .bold))
                    .foregroundStyle(DZ.textPri)
                Spacer()
                Button { app.beginPlaylistForm() } label: {
                    Label(L("New Playlist"), systemImage: "plus")
                }
                .disabled(app.busy || app.libraryLoading)
                .buttonStyle(.glass)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, 24).padding(.top, 20)

            LazyVGrid(columns: cols, spacing: 24) {
                ForEach(playlists) { p in
                    PlaylistCard(playlist: p) { onOpen(p) }
                }
            }
            .padding(.horizontal, 24).padding(.top, 8).padding(.bottom, 24)
        }
        .scrollContentBackground(.hidden)
        .background(DZ.windowBG)
        .sheet(item: $app.playlistForm) { form in
            PlaylistFormView(form: form)
        }
        // Delete (confirm)
        .confirmationDialog(
            Lf("Delete “%@”?", app.deleteTarget?.name ?? ""),
            isPresented: Binding(get: { app.deleteTarget != nil },
                                 set: { if !$0 { app.deleteTarget = nil } }),
            titleVisibility: .visible) {
            Button(L("Delete"), role: .destructive) {
                if let p = app.deleteTarget { app.deletePlaylist(p) }
                app.deleteTarget = nil
            }
            Button(L("Cancel"), role: .cancel) { app.deleteTarget = nil }
        } message: { Text(L("This can't be undone.")) }
    }
}

struct PlaylistCard: View {
    @EnvironmentObject var app: AppState
    let playlist: Playlist
    let onOpen: () -> Void
    @State private var hover = false

    var body: some View {
        Button(action: onOpen) {
            VStack(alignment: .leading, spacing: 8) {
                ZStack(alignment: .bottomTrailing) {
                    Artwork(url: playlist.artworkUrl, size: 170, radius: 8)
                        .shadow(radius: 6, y: 4)
                    if hover {
                        Circle().fill(DZ.fill).frame(width: 40, height: 40)
                            .overlay(Image(systemName: "play.fill").foregroundStyle(.white))
                            .shadow(radius: 4).padding(10)
                            .transition(.scale.combined(with: .opacity))
                    }
                }
                Text(playlist.name).font(.system(size: 13, weight: .medium))
                    .foregroundStyle(DZ.textPri).lineLimit(1)
                Text(Lp("%d tracks", playlist.trackCount)).font(.caption).foregroundStyle(DZ.textSec)
            }
        }
        .buttonStyle(.plain)
        .scaleEffect(hover ? 1.03 : 1)
        .onHover { h in withAnimation(.easeOut(duration: 0.15)) { hover = h } }
        .contextMenu {
            Button { onOpen() } label: { Label(L("Open"), systemImage: "play.fill") }
            if !app.userID.isEmpty, playlist.ownerId == app.userID {
                Button { app.beginPlaylistForm(playlist) } label: { Label(L("Edit Playlist…"), systemImage: "pencil") }
                    .disabled(app.busy || app.libraryLoading)
                Button(role: .destructive) { app.deleteTarget = playlist } label: {
                    Label(L("Delete…"), systemImage: "trash")
                }
            }
            Divider()
            deezerLinkMenuItems(kind: "playlist", id: playlist.id, app: app)
        }
    }
}

// MARK: - Search

struct SearchView: View {
    @EnvironmentObject var app: AppState
    @FocusState private var searchFocused: Bool

    @State private var saved = false

    private var artists: [ArtistInfo] { saved ? app.library?.artists ?? [] : app.searchArtists }
    private var albums: [Album] { saved ? app.library?.albums ?? [] : app.searchAlbums }
    private var playlists: [Playlist] { saved ? app.library?.playlists ?? [] : app.searchPlaylists }

    var body: some View {
        VStack(spacing: 0) {
            HStack {
                Picker(L("Library"), selection: $saved) {
                    Text(L("Search")).tag(false)
                    Text(L("Library")).tag(true)
                }
                .labelsHidden().pickerStyle(.segmented).fixedSize()
                if saved {
                    Spacer()
                    Button { app.refreshLibrary() } label: {
                        Label(L("Refresh"), systemImage: "arrow.clockwise")
                    }.disabled(app.libraryLoading)
                } else {
                    Image(systemName: "magnifyingglass").foregroundStyle(DZ.textSec)
                        .accessibilityHidden(true)
                    TextField(L("Search tracks, albums, playlists"), text: $app.query)
                        .textFieldStyle(.plain).foregroundStyle(DZ.textPri)
                        .focused($searchFocused)
                        .accessibilityLabel(L("Search"))
                        .onSubmit { app.runSearch() }
                    if app.searching { ProgressView().controlSize(.small) }
                }
            }
            .padding(12)
            .background(DZ.panelBG, in: RoundedRectangle(cornerRadius: 12))
            .padding(.horizontal, 24).padding(.top, 18).padding(.bottom, 10)

            List {
                if !saved && app.query.isEmpty && !app.recentSearches.isEmpty { RecentSearches() }
                if !saved && !app.searchTracks.isEmpty {
                    searchSection(L("Tracks"), "track") {
                        ForEach(Array(app.searchTracks.enumerated()), id: \.element.id) { i, t in
                            TrackRowView(index: i, track: t,
                                         isCurrent: app.current?.id == t.id) {
                                app.keepSearch(app.searched)
                                app.play(t, in: app.searchTracks, at: i)
                            }
                            .listRowInsets(EdgeInsets())
                            .listRowBackground(Color.clear)
                        }
                    }
                }
                // By the whole value: an artist and an album can have the same id, and
                // the list would then show one in the other's place.
                if !artists.isEmpty {
                    searchSection(L("Artists"), "artist") {
                        ForEach(artists, id: \.self) { ar in
                            HStack {
                                CompactRow(url: ar.artworkUrl, title: ar.name,
                                           sub: ar.nbFans > 0 ? Lp("%d fans", ar.nbFans) : L("Artist"),
                                           linkKind: "artist", linkId: ar.id) {
                                    keep()
                                    app.openArtist(ar.id)
                                }
                                if let items = app.library?.artists {
                                    favoriteButton("artist", ar.id, items.contains { $0.id == ar.id })
                                }
                            }
                        }
                    }
                }
                if !albums.isEmpty {
                    searchSection(L("Albums"), "album") {
                        ForEach(albums, id: \.self) { a in
                            HStack {
                                CompactRow(url: a.artworkUrl, title: a.name, sub: a.artistLine,
                                           linkKind: "album", linkId: a.id) {
                                    keep()
                                    app.openAlbum(a)
                                }
                                if let items = app.library?.albums {
                                    favoriteButton("album", a.id, items.contains { $0.id == a.id })
                                }
                            }
                        }
                    }
                }
                if !playlists.isEmpty {
                    searchSection(L("Playlists"), "playlist") {
                        ForEach(playlists, id: \.self) { p in
                            HStack {
                                CompactRow(url: p.artworkUrl, title: p.name, sub: Lp("%d tracks", p.trackCount),
                                           linkKind: "playlist", linkId: p.id) {
                                    keep()
                                    app.openPlaylist(p, owned: p.canEdit == true)
                                }
                                if let items = app.library?.playlists {
                                    let match = items.first { $0.id == p.id }
                                    if (match == nil && p.ownerId != app.userID) || (match?.ownerId != nil && match?.ownerId != app.userID) {
                                        favoriteButton("playlist", p.id, match != nil)
                                    }
                                }
                            }
                        }
                    }
                }
                if !saved && !app.searchPodcasts.isEmpty {
                    searchSection(L("Podcasts"), "podcast") {
                        ForEach(app.searchPodcasts, id: \.self) { PodcastResult(podcast: $0, search: app.searched) }
                    }
                }
            }
            .listStyle(.inset)
            .scrollContentBackground(.hidden)
            .overlay {
                if saved {
                    if app.libraryLoading && app.library == nil {
                        ProgressView().controlSize(.large).tint(DZ.fill)
                    } else if app.libraryFailed {
                        ListFailedNote { app.refreshLibrary() }
                    } else if albums.isEmpty && artists.isEmpty && playlists.isEmpty {
                        Text(L("No saved albums, artists or playlists.")).foregroundStyle(DZ.textSec)
                    }
                } else if app.searchFailed {
                    SearchFailed { app.runSearch() }
                } else if app.nothingFound {
                    Text(L("Nothing found.")).foregroundStyle(DZ.textSec)
                }
            }
        }
        .background(DZ.windowBG)
        .onAppear {
            searchFocused = !saved
            app.loadRecentSearches()
            if app.library == nil { app.refreshLibrary() }
        }
        .onChange(of: saved) { if saved { app.refreshLibrary() } }
        .onChange(of: app.query) { app.searchWhileTyping() }
        .onChange(of: app.searchFocusRequest) { saved = false; searchFocused = true }
    }

    // What was opened was worth searching for.
    private func keep() {
        if !saved { app.keepSearch(app.searched) }
    }

    private func favoriteButton(_ kind: String, _ id: String, _ liked: Bool) -> some View {
        Button {
            app.changeFavorite(kind, id: id, on: !liked)
        } label: {
            Image(systemName: liked ? "heart.fill" : "heart")
                .foregroundStyle(liked ? DZ.accent : DZ.textSec)
                .frame(width: 28, height: 28)
        }
        .buttonStyle(.borderless)
        .disabled(app.libraryLoading || app.busy)
        .help(liked ? L("Unlike") : L("Like"))
        .accessibilityLabel(liked ? L("Unlike") : L("Like"))
    }

    private func searchSection<C: View>(_ title: String, _ kind: String, @ViewBuilder _ content: () -> C) -> some View {
        SwiftUI.Section {
            content()
        } header: {
            SearchHeader(title: title, action: saved || app.searchNext[kind] == nil ? nil : L("Show All")) {
                app.keepSearch(app.searched)
                app.showAll(kind, title: title)
            }
        }
    }
}

struct CompactRow: View {
    let url: String
    let title: String
    let sub: String
    var linkKind: String = ""
    var linkId: String = ""
    let onTap: () -> Void
    var body: some View {
        Button(action: onTap) {
            HStack(spacing: 10) {
                Artwork(url: url, size: 36, radius: 4)
                VStack(alignment: .leading, spacing: 1) {
                    Text(title).foregroundStyle(DZ.textPri).lineLimit(1)
                    Text(sub).font(.caption).foregroundStyle(DZ.textSec).lineLimit(1)
                }
                Spacer()
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .listRowBackground(Color.clear)
        .contextMenu {
            LinkedPageItems(kind: linkKind, id: linkId, title: title, artwork: url)
        }
    }
}

// MARK: - Artwork

struct Artwork: View {
    let url: String
    let size: CGFloat
    var radius: CGFloat = 4
    var body: some View {
        AsyncImage(url: URL(string: url)) { phase in
            switch phase {
            case .success(let img): img.resizable().scaledToFill()
            default:
                Rectangle().fill(DZ.panelBG)
                    .overlay(Image(systemName: "music.note").foregroundStyle(DZ.textSec))
            }
        }
        .frame(width: size, height: size)
        .clipShape(RoundedRectangle(cornerRadius: radius))
        .accessibilityHidden(true) // the title next to it says the same
    }
}
