import SwiftUI

struct ArtistView: View {
    let artistID: String
    let artistName: String

    @EnvironmentObject private var player: PlayerController
    @State private var profile: ArtistProfilePage?
    @State private var releases: [Release] = []
    @State private var isLoading = true
    @State private var errorText: String?
    @State private var linkCopied = false

    var body: some View {
        Group {
            if isLoading {
                ProgressView().padding(.top, 60)
            } else if let error = errorText {
                ContentUnavailableMessage(
                    systemImage: "person.wave.2", title: "Couldn't load artist", message: error,
                    retry: { Task { await load() } }
                )
                    .padding(.top, 40)
            } else if let profile {
                // A List, not a ScrollView of rows: swipe actions on TrackRow are
                // ignored outside a List, so Like and Add never appeared here.
                List {
                    Section {
                        VStack(spacing: 8) {
                            RemoteArtwork(url: profile.artist.artworkUrl, cornerRadius: 90)
                                .frame(width: 160, height: 160)
                                .clipShape(Circle())
                            Text(profile.artist.name).font(.title2.bold())
                            if profile.artist.nbFans > 0 {
                                Text("\(profile.artist.nbFans) fans")
                                    .font(.footnote)
                                    .foregroundStyle(.secondary)
                            }
                            Button {
                                player.startArtistRadio(artistID: artistID)
                            } label: {
                                // Not a Label: a list tints its icon, purple on purple.
                                HStack {
                                    Image(systemName: "dot.radiowaves.left.and.right").accessibilityHidden(true)
                                    Text("Start Radio")
                                }
                                .frame(maxWidth: .infinity)
                            }
                            .glassButton(prominent: true)
                            .tint(Palette.fill)
                            .padding(.horizontal, 40)
                            .padding(.top, 4)
                        }
                        .frame(maxWidth: .infinity)
                        .padding(.vertical, 16)
                    }
                    .listRowInsets(EdgeInsets())
                    .listRowBackground(Color.clear)
                    .listRowSeparator(.hidden)

                    if !profile.top.isEmpty {
                        Section {
                            ForEach(Array(profile.top.prefix(10).enumerated()), id: \.element.id) { index, track in
                                TrackRow(track: track, tracks: profile.top, showArtwork: true, indexLabel: index + 1)
                            }
                        } header: {
                            heading("Top Tracks")
                        }
                    }
                    // The profile's albums show until the whole discography is here.
                    if !releases.isEmpty {
                        releaseRail("Albums", "album")
                        releaseRail("EPs", "ep")
                        releaseRail("Singles", "single")
                        releaseRail("Compilations", "compile")
                    } else if !profile.albums.isEmpty {
                        section("Albums") { AlbumRail(albums: profile.albums) }
                    }
                    if !profile.related.isEmpty {
                        section("Fans Also Like") { ArtistRail(artists: profile.related) }
                    }
                }
                .listStyle(.plain)
            }
        }
        .navigationTitle(artistName.isEmpty ? profile?.artist.name ?? "" : artistName)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Menu {
                    DeezerLinks.menuItems(kind: "artist", id: artistID, copied: $linkCopied)
                } label: {
                    Image(systemName: "ellipsis.circle")
                }
                .accessibilityLabel("More")
            }
        }
        .linkCopiedAlert($linkCopied)
        .task { await load() }
        .task { releases = (try? await Engine.discography(artistID)) ?? releases }
        .refreshable { await load() }
        .opensPages {
            if case .artist(let id, _) = $0 { id == artistID } else { false }
        }
    }

    /// The year tells an artist's releases apart, not the artist.
    @ViewBuilder private func releaseRail(_ title: LocalizedStringKey, _ kind: String) -> some View {
        let shown = releases.filter { $0.kind == kind }
        if !shown.isEmpty {
            section(title) {
                AlbumRail(albums: shown.map(\.album), captions: shown.map { String($0.releaseDate.prefix(4)) })
            }
        }
    }

    /// The rail reaches both edges of the list, its heading does not.
    private func section<Rail: View>(_ title: LocalizedStringKey, @ViewBuilder rail: () -> Rail) -> some View {
        Section {
            rail()
                .listRowInsets(EdgeInsets())
                .listRowSeparator(.hidden)
        } header: {
            heading(title).padding(.leading, 4) // in line with the covers
        }
    }

    private func heading(_ title: LocalizedStringKey) -> some View {
        Text(title).font(.title2.bold()).foregroundStyle(Color.primary)
    }

    private func load() async {
        isLoading = profile == nil
        do {
            profile = try await Engine.artistProfile(artistID)
            errorText = nil
        } catch {
            if profile == nil { errorText = error.localizedDescription }
        }
        isLoading = false
    }
}
