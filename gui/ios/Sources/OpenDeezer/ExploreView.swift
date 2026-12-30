import SwiftUI

/// A genre or a themed radio.
struct Theme: Decodable, Hashable, Identifiable {
    let id, name, artworkUrl: String
}

struct ExploreResponse: Decodable {
    let genres, stations: [Theme]
    let albums: [Album]
    var isEmpty: Bool { genres.isEmpty && stations.isEmpty && albums.isEmpty }
}

/// Albums, genres and radios to browse without typing a search.
struct ExploreView: View {
    @EnvironmentObject private var player: PlayerController
    @State private var found: ExploreResponse?
    @State private var isLoading = true
    @State private var errorText: String?
    /// The radio that is about to play.
    @State private var starting: Theme?
    @State private var radioFailed = false
    @Environment(\.horizontalSizeClass) private var widthClass
    @Environment(\.dynamicTypeSize) private var typeSize

    var body: some View {
        ScrollView {
            if isLoading {
                ProgressView().padding(.top, 60)
            } else if let found, !found.isEmpty {
                VStack(alignment: .leading, spacing: 28) {
                    if !found.albums.isEmpty {
                        SectionHeader(title: "Picked by Deezer")
                        AlbumRail(albums: found.albums)
                    }
                    if !found.genres.isEmpty {
                        SectionHeader(title: "Genres")
                        grid(found.genres) { genre in
                            NavigationLink { ChartsView(genre: genre) } label: { ThemeTile(theme: genre) }
                        }
                    }
                    if !found.stations.isEmpty {
                        SectionHeader(title: "Radios")
                        grid(found.stations) { station in
                            Button { play(station) } label: {
                                ThemeTile(theme: station, isStarting: starting == station)
                            }
                        }
                    }
                }
                .padding(.vertical, 12)
            } else {
                ContentUnavailableMessage(
                    systemImage: "square.grid.2x2", title: "Nothing to explore right now.",
                    message: errorText ?? String(localized: "Try again later."), retry: { Task { await load() } }
                )
                .padding(.top, 40)
            }
        }
        .navigationTitle("Explore")
        .opensPages()
        .alert("Couldn't start the radio", isPresented: $radioFailed) {
            Button("Done", role: .cancel) {}
        }
        .task { if found == nil { await load() } } // Back from a page finds it as it was
        .refreshable { await load() }
    }

    private func grid<Tile: View>(_ themes: [Theme], @ViewBuilder tile: @escaping (Theme) -> Tile) -> some View {
        // Three to a row on an iPhone: there are about a hundred.
        let width: CGFloat = widthClass == .regular || typeSize.isAccessibilitySize ? 140 : 100
        return LazyVGrid(columns: [GridItem(.adaptive(minimum: width, maximum: 200), spacing: 16, alignment: .top)], spacing: 20) {
            ForEach(themes) { tile($0) }
        }
        .buttonStyle(.plain)
        .padding(.horizontal, 20)
    }

    private func play(_ station: Theme) {
        guard starting == nil else { return }
        starting = station
        Task {
            radioFailed = !(await player.startStation(station))
            starting = nil
        }
    }

    private func load() async {
        isLoading = found == nil
        do {
            found = try await Engine.explore()
            errorText = nil
        } catch {
            if found == nil { errorText = error.localizedDescription }
        }
        isLoading = false
    }
}

private struct ThemeTile: View {
    let theme: Theme
    var isStarting = false

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            RemoteArtwork(url: theme.artworkUrl, cornerRadius: 10)
                .aspectRatio(1, contentMode: .fit)
                .overlay {
                    if isStarting {
                        ProgressView()
                            .padding(12)
                            .background(.regularMaterial, in: Circle())
                    }
                }
            Text(theme.name)
                .font(.subheadline.weight(.semibold))
                .foregroundStyle(.primary)
                .lineLimit(2)
                .multilineTextAlignment(.leading)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .contentShape(Rectangle())
    }
}
