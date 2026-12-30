import Combine
import SwiftUI

/// Which part of the app is showing, for the views and for the keyboard.
@MainActor
final class Navigation: ObservableObject {
    static let shared = Navigation()

    /// The last ones are only in the sidebar of an iPad; elsewhere they open from Home and Library.
    enum Section: Hashable { case home, search, library, liked, flow, explore, charts, podcasts, history }
    /// What Now Playing shows with the player: beside it on an iPad, over it elsewhere.
    enum Panel: Identifiable {
        case lyrics, queue
        var id: Self { self }
    }

    /// A page that a song's menu, its details, the player or a link asks for.
    enum Page: Hashable {
        case album(Album), albumOf(Track), artist(id: String, name: String), playlist(Playlist), podcast(Podcast)
    }

    @Published var section: Section = .home
    @Published var showNowPlaying = false {
        // The search field would keep the cursor under the player, and take the first
        // tap there. Only the cursor goes: `isSearching = false` would empty the field.
        didSet {
            guard showNowPlaying, !oldValue, isSearching else { return }
            UIApplication.shared.sendAction(#selector(UIResponder.resignFirstResponder), to: nil, from: nil, for: nil)
        }
    }
    /// On an iPad, rather than a sheet.
    @Published var nowPlayingFillsWindow = false
    @Published var panel: Panel?
    /// The Connect devices, over the player.
    @Published var showDevices = false
    @Published var isSearching = false
    /// Goes up with each ⌘F.
    @Published private(set) var searchRequest = 0

    /// What the page on screen opens over itself, see `opensPages`.
    fileprivate let requests = PassthroughSubject<Page, Never>()
    /// The pages on screen, the last to appear at the end. The only one stays
    /// when the player covers it.
    private var pages: [UUID] = []

    private init() {}

    fileprivate func pageAppeared(_ id: UUID) { pages.removeAll { $0 == id }; pages.append(id) }
    fileprivate func pageDisappeared(_ id: UUID) { if pages.count > 1 { pages.removeAll { $0 == id } } }
    fileprivate func isOnScreen(_ id: UUID) -> Bool { pages.last == id }

    /// Opens a page under the player, which closes.
    func open(_ page: Page) {
        showNowPlaying = false
        requests.send(page)
    }

    func show(_ section: Section) {
        showNowPlaying = false
        self.section = section
    }

    func search() {
        show(.search)
        isSearching = true
        searchRequest += 1
    }

    func toggle(_ panel: Panel) {
        showDevices = false
        self.panel = showNowPlaying && self.panel == panel ? nil : panel
        showNowPlaying = true
    }

    /// Closes what is on top: the downloads, the devices or a panel over the player, then the player.
    func close() {
        if DownloadStore.shared.exportSheet != nil {
            DownloadStore.shared.exportSheet = nil
        } else if showDevices {
            showDevices = false
        } else if panel != nil, !nowPlayingFillsWindow {
            panel = nil
        } else {
            showNowPlaying = false
        }
    }

    func reset() {
        section = .home
        showNowPlaying = false
        panel = nil
        showDevices = false
        isSearching = false
    }
}

extension View {
    /// Lets this page open what `Navigation.open` asks for while it is the one
    /// on screen, unless it `isAbout` that already.
    /// `isCovered` tells it whether such a page is over it.
    func opensPages(isCovered: Binding<Bool> = .constant(false), isAbout: @escaping (Navigation.Page) -> Bool = { _ in false }) -> some View {
        modifier(PageOpener(isAbout: isAbout, isCovered: isCovered))
    }
}

private struct PageOpener: ViewModifier {
    let isAbout: (Navigation.Page) -> Bool
    @Binding var isCovered: Bool
    @State private var id = UUID()
    @State private var next: Navigation.Page?

    func body(content: Content) -> some View {
        content
            .onAppear { Navigation.shared.pageAppeared(id) }
            .onDisappear { Navigation.shared.pageDisappeared(id) }
            .onReceive(Navigation.shared.requests) { page in
                if Navigation.shared.isOnScreen(id), !isAbout(page) { next = page }
            }
            .onChange(of: next) { isCovered = next != nil }
            .navigationDestination(item: $next) { page in
                switch page {
                case .album(let album): AlbumDetailView(album: album)
                case .albumOf(let track): AlbumDetailView(of: track)
                case .artist(let id, let name): ArtistView(artistID: id, artistName: name)
                case .playlist(let playlist): PlaylistDetailView(playlist: playlist)
                case .podcast(let podcast): PodcastDetailView(podcast: podcast)
                }
            }
    }
}
