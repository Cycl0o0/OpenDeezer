import SwiftUI

/// Apple-Music-style shell: Home / Search / Library tabs with the now-playing
/// mini player docked above the tab bar. On iOS 26 it's the system
/// `tabViewBottomAccessory` (native Liquid-Glass dock that sits *above* the tab
/// bar and morphs with it); on 17-25 it's a floating glass pill via
/// `safeAreaInset`. Either way, tapping it opens the full Now Playing sheet.
struct MainTabView: View {
    @EnvironmentObject private var player: PlayerController
    @EnvironmentObject private var updates: UpdateStore
    @EnvironmentObject private var downloads: DownloadStore

    @ObservedObject private var navigation = Navigation.shared
    @Environment(\.horizontalSizeClass) private var widthClass
    @Environment(\.verticalSizeClass) private var heightClass

    /// An iPad, unless the window is narrow. A large iPhone on its side is wide, but not high.
    private var isRoomy: Bool { widthClass == .regular && heightClass == .regular }

    var body: some View {
        // A stack, not a safe-area inset: on iOS 26 the tabs ignore the inset and
        // the banner would cover the top of each page.
        VStack(spacing: 0) {
            UpdateBanner()
            content
        }
        .background(Color(.systemBackground))
            .motion(.spring(response: 0.4, dampingFraction: 0.85), value: player.hasNowPlaying)
            .motion(.spring(response: 0.4, dampingFraction: 0.85), value: updates.hasUpdate)
            .motion(.spring(response: 0.4, dampingFraction: 0.85), value: downloads.status)
            .downloadWarning(downloads, active: !navigation.showNowPlaying)
            .sheet(isPresented: nowPlaying(fillsWindow: false)) {
                NowPlayingView()
                    .presentationDragIndicator(.visible)
            }
            .fullScreenCover(isPresented: nowPlaying(fillsWindow: true)) { NowPlayingView() }
            // Decided before it opens: it stays as it is while the window is resized.
            .onChange(of: isRoomy, initial: true) { _, roomy in
                if !navigation.showNowPlaying { navigation.nowPlayingFillsWindow = roomy }
                if !roomy, ![.home, .search, .library].contains(navigation.section) {
                    navigation.section = .library
                }
            }
            .onChange(of: navigation.showNowPlaying) { _, shown in
                guard !shown else { return }
                navigation.nowPlayingFillsWindow = isRoomy
                navigation.panel = nil
                navigation.showDevices = false
            }
            .onAppear { navigation.reset() }
            .onChange(of: downloads.status) { _, status in
                if let status { UIAccessibility.post(notification: .announcement, argument: status) }
            }
            .task { updates.checkOnce() }
    }

    /// Transient download-status note (saved path / error / in-flight), at the
    /// top so that it never covers the tab bar or the mini player. Tap to dismiss.
    @ViewBuilder private var downloadToast: some View {
        if let status = downloads.status {
            Button { downloads.dismiss() } label: {
                Text(status)
                    .font(.footnote)
                    .foregroundStyle(.primary)
                    .multilineTextAlignment(.center)
                    .padding(.horizontal, 16)
                    .padding(.vertical, 10)
                    .frame(maxWidth: 360, minHeight: 44)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityHint("Dismiss")
            .glassCard(cornerRadius: 22)
            .padding(.horizontal, 24)
            .padding(.top, isRoomy ? 60 : 6) // an iPad has its tabs at the top
            .transition(.move(edge: .top).combined(with: .opacity))
        }
    }

    @ViewBuilder private var content: some View {
        if #available(iOS 26.0, *) {
            tabs
                .tabViewBottomAccessory {
                    if player.hasNowPlaying {
                        MiniPlayerView(accessory: true) { navigation.showNowPlaying = true }
                    }
                }
        } else {
            tabs
                .safeAreaInset(edge: .bottom, spacing: 0) {
                    if player.hasNowPlaying {
                        MiniPlayerView { navigation.showNowPlaying = true }
                            .padding(.horizontal, 8)
                            .padding(.bottom, 6)
                            .transition(.move(edge: .bottom).combined(with: .opacity))
                    }
                }
        }
    }

    private func nowPlaying(fillsWindow: Bool) -> Binding<Bool> {
        Binding(get: { navigation.showNowPlaying && navigation.nowPlayingFillsWindow == fillsWindow },
                set: { navigation.showNowPlaying = $0 })
    }

    private var tabs: some View {
        tabView.overlay(alignment: .top) { downloadToast }
    }

    @ViewBuilder private var tabView: some View {
        if #available(iOS 18.0, *) {
            TabView(selection: $navigation.section) {
                Tab("Home", systemImage: "house.fill", value: .home) { NavigationStack { HomeView() } }
                Tab("Search", systemImage: "magnifyingglass", value: .search) { NavigationStack { SearchView() } }
                Tab("Library", systemImage: "music.note.list", value: .library) { NavigationStack { LibraryView() } }
                if isRoomy {
                    Tab("Liked Songs", systemImage: "heart.fill", value: Navigation.Section.liked) { NavigationStack { LikedSongsView() } }
                        .tabPlacement(.sidebarOnly)
                    Tab("Flow", systemImage: "waveform", value: Navigation.Section.flow) { NavigationStack { FlowView() } }
                        .tabPlacement(.sidebarOnly)
                    Tab("Explore", systemImage: "square.grid.2x2.fill", value: Navigation.Section.explore) { NavigationStack { ExploreView() } }
                        .tabPlacement(.sidebarOnly)
                    Tab("Charts", systemImage: "chart.line.uptrend.xyaxis", value: Navigation.Section.charts) { NavigationStack { ChartsView() } }
                        .tabPlacement(.sidebarOnly)
                    Tab("Podcasts", systemImage: "mic.fill", value: Navigation.Section.podcasts) { NavigationStack { PodcastsView() } }
                        .tabPlacement(.sidebarOnly)
                    Tab("Recently Played", systemImage: "clock.arrow.circlepath", value: Navigation.Section.history) { NavigationStack { HistoryView() } }
                        .tabPlacement(.sidebarOnly)
                }
            }
            .tabViewStyle(.sidebarAdaptable)
        } else {
            TabView(selection: $navigation.section) {
                NavigationStack { HomeView() }
                    .tabItem { Label("Home", systemImage: "house.fill") }
                    .tag(Navigation.Section.home)

                NavigationStack { SearchView() }
                    .tabItem { Label("Search", systemImage: "magnifyingglass") }
                    .tag(Navigation.Section.search)

                NavigationStack { LibraryView() }
                    .tabItem { Label("Library", systemImage: "music.note.list") }
                    .tag(Navigation.Section.library)
            }
        }
    }
}
