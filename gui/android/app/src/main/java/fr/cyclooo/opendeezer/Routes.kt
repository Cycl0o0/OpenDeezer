package fr.cyclooo.opendeezer

import android.net.Uri

/** Navigation routes. Display names are URL-encoded into path arguments. */
object Routes {
    const val HOME = "home"
    const val LIBRARY = "library"
    const val LIKED = "liked"
    const val PLAYLISTS = "playlists"
    const val FLOW = "flow"
    const val CHARTS = "charts"
    const val EXPLORE = "explore"
    const val SEARCH = "search"
    const val PODCASTS = "podcasts"
    const val NOW_PLAYING = "now_playing"
    const val LYRICS = "lyrics"
    const val QUEUE = "queue"
    const val SETTINGS = "settings"
    const val EQUALIZER = "equalizer"
    const val HISTORY = "history"

    const val PLAYLIST = "playlist/{id}/{name}"
    const val ALBUM = "album/{id}/{name}"

    /** The album of a song, from the song's id. */
    const val ALBUM_OF = "album_of/{id}/{name}"
    const val ARTIST = "artist/{id}/{name}"
    const val PODCAST = "podcast/{id}/{name}"
    const val GENRE = "genre/{id}/{name}"

    /** Every result of one type for a search. */
    const val RESULTS = "results/{type}/{query}"

    private fun enc(s: String) = Uri.encode(s.ifBlank { " " })

    fun playlist(id: String, name: String) = "playlist/$id/${enc(name)}"
    fun album(id: String, name: String) = "album/$id/${enc(name)}"
    fun albumOf(trackId: String, name: String) = "album_of/$trackId/${enc(name)}"
    fun artist(id: String, name: String) = "artist/$id/${enc(name)}"
    fun podcast(id: String, name: String) = "podcast/$id/${enc(name)}"
    fun results(type: String, query: String) = "results/$type/${enc(query)}"
    fun genre(id: String, name: String) = "genre/$id/${enc(name)}"
}
