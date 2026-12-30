import Foundation

/// Caches the user's favorites + playlists so the "liked" heart and library
/// lists stay in sync across every screen without refetching constantly.
@MainActor
final class LibraryStore: ObservableObject {
    static let shared = LibraryStore()

    @Published private(set) var favorites: [Track] = []
    @Published private(set) var favoriteIDs: Set<String> = []
    @Published private(set) var playlists: [Playlist] = []
    @Published private(set) var shelves: LibrarySnapshot?
    @Published private(set) var updatingShelf = false
    @Published var editFailed = false
    private var shelfRequest = 0
    @Published private(set) var favoritesFailed = false
    @Published private(set) var playlistsFailed = false
    @Published private(set) var isLoading = false

    /// Bumped by `clearProfile()`. A fetch that was started for the previous
    /// listener compares it on return and drops its result, so a slow answer
    /// cannot put that listener's lists back after they were cleared.
    private var profileEpoch = 0

    /// Goes up when a heart changes and when Deezer has answered: likes that
    /// were asked for before may not have that change yet.
    private var likeChanges = 0
    private var likesUnderWay = 0
    /// An answer was dropped or a change refused: read the likes again.
    private var likesOutdated = false

    private init() {}

    func clearProfile() {
        PodcastLibrary.shared.clear()
        profileEpoch += 1
        likesUnderWay = 0
        likesOutdated = false
        shelfRequest += 1
        shelves = nil
        updatingShelf = false
        editFailed = false
        isLoading = false
        favorites = []
        favoriteIDs = []
        playlists = []
        favoritesFailed = false
        playlistsFailed = false
    }

    func refreshAll() async {
        let epoch = profileEpoch
        isLoading = true
        async let f: Void = refreshFavorites()
        async let p: Void = refreshPlaylists()
        _ = await (f, p)
        if epoch == profileEpoch { isLoading = false }
    }

    func refreshFavorites() async {
        let epoch = profileEpoch
        let changes = likeChanges
        do {
            let tracks = try await Engine.favorites()
            guard epoch == profileEpoch else { return }
            guard changes == likeChanges, likesUnderWay == 0 else { return await rereadLikes() }
            favorites = tracks
            favoriteIDs = Set(tracks.map(\.id))
            favoritesFailed = false
        } catch {
            guard epoch == profileEpoch else { return }
            favoritesFailed = true
        }
    }

    /// Refresh only the liked-track id set via the lightweight `favoriteIDs`
    /// fetch (no full track objects), so the heart is truthful for any track
    /// without the heavier favorites refresh. Skips overwriting on an empty
    /// result — the engine returns "[]" on a transient fetch failure too, and we
    /// don't want a blip to wipe every heart. `toggleFavorite` still handles the
    /// unlike-your-last-favorite case optimistically.
    func refreshFavoriteIDs() async {
        let epoch = profileEpoch
        let changes = likeChanges
        let ids = await Engine.favoriteIDs()
        guard !ids.isEmpty, epoch == profileEpoch else { return }
        guard changes == likeChanges, likesUnderWay == 0 else { return await rereadLikes() }
        favoriteIDs = Set(ids)
    }

    /// Reads the likes again, or leaves that to the last change under way.
    private func rereadLikes() async {
        likesOutdated = likesUnderWay > 0
        if !likesOutdated { await refreshFavorites() }
    }

    func refreshPlaylists() async {
        let listener = Engine.libraryListener
        shelfRequest += 1
        let request = shelfRequest
        let snapshot = try? await Engine.library()
        guard request == shelfRequest, listener == Engine.libraryListener else { return }
        shelves = snapshot?.listener == listener ? snapshot : nil
        playlistsFailed = shelves?.playlists == nil
        if let lists = shelves?.playlists { playlists = lists }
    }

    func owns(_ playlist: Playlist) -> Bool {
        guard let owner = playlist.ownerId, !owner.isEmpty else { return false }
        return owner == SessionStore.shared.account?.userId
    }

    func canContribute(_ playlist: Playlist) -> Bool {
        owns(playlist) || playlist.canEdit == true
    }

    func setSaved(_ kind: String, id: String, on: Bool) {
        guard let listener = shelves?.listener, !updatingShelf else { return }
        let epoch = profileEpoch
        updatingShelf = true
        Task {
            let ok = await Engine.setLibraryFavorite(listener, kind: kind, id: id, on: on)
            guard epoch == profileEpoch else { return }
            if ok { await refreshPlaylists() }
            guard epoch == profileEpoch else { return }
            updatingShelf = false
            editFailed = !ok
        }
    }

    func isFavorite(_ id: String) -> Bool { favoriteIDs.contains(id) }

    /// The heart changes at once, and goes back if Deezer refuses. During a switch the engine
    /// can already have the next listener: nothing may change then.
    func toggleFavorite(_ track: Track) {
        let session = SessionStore.shared, listener = Engine.libraryListener
        guard session.phase == .ready, session.listenerEpoch != nil, !listener.isEmpty else { return }
        let id = track.id, epoch = profileEpoch, on = !isFavorite(id)
        setHeart(track, on)
        likeChanges += 1
        likesUnderWay += 1
        Task {
            let accepted = await Engine.setLibraryFavorite(listener, kind: "track", id: id, on: on)
            guard epoch == profileEpoch else { return }
            likeChanges += 1
            likesUnderWay -= 1
            if !accepted {
                if isFavorite(id) == on { setHeart(track, !on) }
                likesOutdated = true
            }
            if likesOutdated { await rereadLikes() }
        }
    }

    private func setHeart(_ track: Track, _ on: Bool) {
        favorites.removeAll { $0.id == track.id }
        if on {
            favoriteIDs.insert(track.id)
            favorites.insert(track, at: 0)
        } else {
            favoriteIDs.remove(track.id)
        }
    }

    func deletePlaylist(_ id: String, listener: String) async -> Bool {
        let deleted = await Engine.editPlaylist(listener, action: "delete", id: id)
        guard listener == Engine.libraryListener else { return false }
        await refreshPlaylists()
        return deleted && listener == Engine.libraryListener
    }
}
