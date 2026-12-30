package fr.cyclooo.opendeezer.player

import android.content.Context
import android.net.Uri
import android.provider.MediaStore
import android.support.v4.media.MediaBrowserCompat.MediaItem
import android.support.v4.media.MediaDescriptionCompat
import fr.cyclooo.opendeezer.R
import fr.cyclooo.opendeezer.engine.Engine
import fr.cyclooo.opendeezer.engine.FlowMix
import fr.cyclooo.opendeezer.engine.Json
import fr.cyclooo.opendeezer.engine.MixChoice
import fr.cyclooo.opendeezer.engine.Track
import fr.cyclooo.opendeezer.engine.asTrack
import java.text.Normalizer
import kotlin.coroutines.resume
import kotlinx.coroutines.suspendCancellableCoroutine
import org.json.JSONObject

/** A song in a list of [MediaTree]: the list, its row there, and its id in case the list has changed since. */
internal data class MediaPlace(val list: String, val row: Int, val track: String) {
    val mediaId get() = "$list|$row|$track"

    /** Where the song is in [rows]; null when it is gone. */
    fun find(rows: List<Track>): Int? =
        if (rows.getOrNull(row)?.id == track) row else rows.indexOfFirst { it.id == track }.takeIf { it >= 0 }

    companion object {
        fun parse(mediaId: String): MediaPlace? {
            val parts = mediaId.split('|')
            val row = parts.getOrNull(1)?.toIntOrNull()
            return if (parts.size == 3 && row != null) MediaPlace(parts[0], row, parts[2]) else null
        }
    }
}

/** What was asked for by voice: [name] is the thing itself, [words] what Deezer is asked. */
internal data class Asked(val kind: Kind, val name: String, val words: String) {
    enum class Kind { ANY, SONG, ARTIST, ALBUM, PLAYLIST }

    companion object {
        /** The assistant may say in [extra] what it understood. Without that there is only [query]. */
        @Suppress("DEPRECATION") // the assistant still sends the playlist constants
        fun from(query: String, extra: (String) -> String?): Asked {
            val artist = extra(MediaStore.EXTRA_MEDIA_ARTIST).orEmpty()
            val (kind, said) = when (extra(MediaStore.EXTRA_MEDIA_FOCUS)) {
                MediaStore.Audio.Media.ENTRY_CONTENT_TYPE -> Kind.SONG to extra(MediaStore.EXTRA_MEDIA_TITLE)
                MediaStore.Audio.Artists.ENTRY_CONTENT_TYPE -> Kind.ARTIST to artist
                MediaStore.Audio.Albums.ENTRY_CONTENT_TYPE -> Kind.ALBUM to extra(MediaStore.EXTRA_MEDIA_ALBUM)
                MediaStore.Audio.Playlists.ENTRY_CONTENT_TYPE -> Kind.PLAYLIST to extra(MediaStore.EXTRA_MEDIA_PLAYLIST)
                // Songs with "jazz" in the title are not what "play jazz" means.
                MediaStore.Audio.Genres.ENTRY_CONTENT_TYPE -> Kind.PLAYLIST to extra(MediaStore.EXTRA_MEDIA_GENRE)
                else -> Kind.ANY to null
            }
            val name = said?.trim().orEmpty().ifEmpty { query.trim() }
            val words = if (kind == Kind.SONG || kind == Kind.ALBUM) "$name $artist".trim() else name
            return Asked(kind, name, words)
        }
    }
}

/** Letters and digits only, without accents: what is said is not written as Deezer writes it. */
internal fun String.plain(): String =
    Normalizer.normalize(lowercase(), Normalizer.Form.NFD).filter(Char::isLetterOrDigit)

/**
 * What a car browses and plays while no window of the app is open: Flow and its
 * mixes, Liked Songs, the playlists and what was played last. A song plays with
 * the list it was chosen from.
 */
internal class MediaTree(private val context: Context, private val player: PlayerController) {

    // The lists shown last, so that choosing a song does not read its list again.
    private val lists = LinkedHashMap<String, List<Track>>()

    /** A car shows four lists at most on its first level. */
    fun root(): List<MediaItem> = listOf(
        folder(LIKED, context.getString(R.string.home_liked), icon = R.drawable.ic_car_liked),
        folder(PLAYLISTS, context.getString(R.string.playlists_title), icon = R.drawable.ic_car_playlists),
        folder(FLOW, "Flow", icon = R.drawable.ic_car_flow),
        folder(RECENT, context.getString(R.string.history_title), icon = R.drawable.ic_car_recent),
    )

    /**
     * The entries of [parent]; null when they could not be read. The system passes them
     * on in one message of at most a megabyte, so a long list ends early on the car's
     * screen. It still plays to its end.
     */
    suspend fun children(parent: String): List<MediaItem>? {
        val wanted = player.listenerGuard()
        val items = when (parent) {
            FLOW -> mixes()
            PLAYLISTS -> playlists()
            else -> read(parent)?.take(SHOWN)?.mapIndexed { i, t ->
                song(MediaPlace(parent, i, t.id).mediaId, t.name, t.artistLine)
            }
        }
        return items.takeIf { wanted() }
    }

    /** Whether [id] is the list of cached songs or one of them: no login is needed for those. */
    fun isCached(id: String): Boolean = id.substringBefore('|') == CACHED

    /** Plays the entry [mediaId]; false when that did not work. */
    suspend fun play(mediaId: String): Boolean {
        if (mediaId.startsWith("$FLOW/")) return playFlow(mediaId.removePrefix("$FLOW/"))
        val place = MediaPlace.parse(mediaId) ?: return false
        val rows = lists[place.list] ?: read(place.list) ?: return false
        player.playQueue(rows, place.find(rows) ?: return false)
        return true
    }

    /** Plays the whole of [list]; false when there is nothing in it. */
    suspend fun playAll(list: String): Boolean = play(read(list))

    /** Plays what was [asked] for; false when nothing fits. The listener's own lists come first. */
    suspend fun play(asked: Asked): Boolean {
        val wanted = player.listenerGuard()
        val name = asked.name.plain()
        val any = asked.kind == Asked.Kind.ANY
        if (name.isNotEmpty() && (any || asked.kind == Asked.Kind.PLAYLIST)) {
            if (name.endsWith(context.getString(R.string.home_liked).plain())) return playAll(LIKED) // "my liked songs"
            if (name == "flow") return playFlow("")
            Engine.playlistsOrNull()?.find { it.name.plain() == name }?.let {
                return wanted() && playAll("$PLAYLISTS/${it.id}")
            }
        }
        val found = Engine.searchOrNull(asked.words) ?: return false
        val artist = found.artists.firstOrNull()?.takeIf { asked.kind == Asked.Kind.ARTIST || any && it.name.plain() == name }
        val album = found.albums.firstOrNull()?.takeIf {
            asked.kind == Asked.Kind.ALBUM || any && it.name.plain() == name && found.tracks.firstOrNull()?.name?.plain() != name
        }
        val playlist = found.playlists.firstOrNull()?.takeIf { asked.kind == Asked.Kind.PLAYLIST }
        val rows = when {
            artist != null -> Engine.artistTopOrNull(artist.id)
            album != null -> Engine.albumTracksOrNull(album.id)
            playlist != null -> Engine.playlistTracksOrNull(playlist.id)
            else -> null
        }
        return wanted() && (play(rows) || play(found.tracks))
    }

    private fun play(rows: List<Track>?): Boolean {
        if (rows.isNullOrEmpty()) return false
        player.playQueue(rows, 0)
        return true
    }

    /** Another listener: nothing of the last one may be shown or played. */
    fun forget() = lists.clear()

    private suspend fun read(list: String): List<Track>? {
        val wanted = player.listenerGuard()
        val rows = when {
            list == LIKED -> Engine.favoritesOrNull()
            list == CACHED -> Engine.cacheInfo().tracks.map { it.asTrack() }
            list == RECENT -> Engine.historyRecent(100).map { it.asTrack() }.distinctBy { it.id }
            list.startsWith("$PLAYLISTS/") -> Engine.playlistTracksOrNull(list.removePrefix("$PLAYLISTS/"))
            else -> null
        } ?: return null
        if (!wanted()) return null
        lists.remove(list)
        lists[list] = rows
        if (lists.size > 4) lists.remove(lists.keys.first())
        return rows
    }

    // The songs kept on the phone come first. In a tunnel they are all there is.
    private suspend fun playlists(): List<MediaItem>? {
        val cached = if (Engine.cacheInfo().tracks.isEmpty()) emptyList() else
            listOf(folder(CACHED, context.getString(R.string.settings_cached_tracks)))
        val own = Engine.playlistsOrNull()?.take(SHOWN)?.map { folder("$PLAYLISTS/${it.id}", it.name, it.owner) }
        return if (own == null) cached.ifEmpty { null } else cached + own
    }

    // ---- Flow ----

    private suspend fun mixes(): List<MediaItem>? {
        val mix = openFlow() ?: return null
        mix.discover()
        player.closePreview(mix)
        return listOf(song("$FLOW/", "Flow")) + mix.choices.map { song("$FLOW/${it.id}", it.title) }
    }

    private suspend fun playFlow(id: String): Boolean {
        var mix = openFlow() ?: return false
        if (id.isNotEmpty()) {
            mix.discover()
            val choice = mix.choices.find { it.id == id }
            if (choice == null) {
                player.closePreview(mix)
                return false
            }
            mix = openFlow(mix, choice) ?: return false
        }
        val started = suspendCancellableCoroutine { done ->
            player.playMix(mix, 0) { if (done.isActive) done.resume(it) }
        }
        if (!started) player.closePreview(mix)
        return started
    }

    private suspend fun openFlow(from: FlowMix? = null, choice: MixChoice? = null): FlowMix? {
        val listener = Engine.libraryListener()
        val request = JSONObject().put("action", if (choice == null) "start" else "tune")
        if (from != null && choice != null) request.put("handle", from.handle).put("tuner", choice.id)
        val reply = player.openMix { Engine.flowSession(listener, request) }
        from?.let(player::closePreview)
        val handle = reply?.optString("handle").orEmpty()
        if (handle.isEmpty()) return null
        val mix = FlowMix(listener, handle, choice?.title.orEmpty(), Json.tracks(reply.toString()))
        if (reply?.optString("status") == "ok" && mix.rows.isNotEmpty() && mix.current) return mix
        player.closePreview(mix)
        return null
    }

    private fun folder(id: String, title: String, subtitle: String = "", icon: Int? = null) =
        MediaItem(describe(id, title, subtitle, icon), MediaItem.FLAG_BROWSABLE)

    private fun song(id: String, title: String, subtitle: String = "") =
        MediaItem(describe(id, title, subtitle), MediaItem.FLAG_PLAYABLE)

    private fun describe(id: String, title: String, subtitle: String, icon: Int? = null) =
        MediaDescriptionCompat.Builder().setMediaId(id).setTitle(title).setSubtitle(subtitle.ifBlank { null })
            .setIconUri(icon?.let { Uri.parse("android.resource://${context.packageName}/$it") }).build()

    companion object {
        const val ROOT = "root"
        const val LIKED = "liked"
        const val PLAYLISTS = "playlists"
        const val FLOW = "flow"
        const val RECENT = "recent"
        const val CACHED = "cached"
        private const val SHOWN = 500
    }
}
