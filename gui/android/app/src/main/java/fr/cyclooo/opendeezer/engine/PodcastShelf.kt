package fr.cyclooo.opendeezer.engine

import org.json.JSONObject

internal class PodcastShelf(
    val shows: List<Podcast>,
    val progress: Map<String, Progress>,
    val latest: List<Episode>,
    val missing: Int,
) {
    class Progress(val played: Boolean, private val position: Long) {
        fun resume(duration: Long): Long =
            if (played || position <= 0 || (duration > 0 && position >= duration)) 0 else position
    }

    private val followed = shows.map { it.id }.toSet()

    fun followRequest(show: Podcast): JSONObject = JSONObject()
        .put("action", if (show.id in followed) "unfollow" else "follow")
        .put("show", JSONObject().put("id", show.id).put("name", show.name).put("artworkUrl", show.artworkUrl))

    fun playedRequest(id: String): JSONObject = JSONObject()
        .put("action", if (progress[id]?.played == true) "unplayed" else "played")
        .put("id", id)

    fun follows(id: String) = id in followed

    fun withProgressOn(source: PodcastShelf): PodcastShelf {
        if (source.latest.isEmpty()) return this
        // Match the native feed: unplayed first, then newest date within each group.
        val reordered = source.latest.sortedWith(
            compareBy<Episode> { progress[it.id]?.played == true }.thenByDescending { it.releaseDate },
        )
        return PodcastShelf(shows, progress, reordered, source.missing)
    }

    companion object {
        fun decode(raw: String?, listener: String): PodcastShelf? = runCatching {
            val obj = JSONObject(raw ?: return null)
            if (listener.isBlank() || obj.getString("listener") != listener || obj.has("error")) return null
            val shows = obj.getJSONArray("shows")
            val episodes = obj.getJSONObject("episodes")
            val latest = obj.optJSONArray("latest")
            PodcastShelf(
                List(shows.length()) { i ->
                    val show = shows.getJSONObject(i)
                    Podcast(show.getString("id"), show.getString("name"), "", show.optString("artworkUrl"), 0)
                },
                episodes.keys().asSequence().associateWith { id ->
                    val row = episodes.getJSONObject(id)
                    Progress(row.optBoolean("played"), row.optLong("positionMs"))
                },
                if (latest == null) emptyList() else Json.episodeRows(latest),
                obj.getInt("missing"),
            )
        }.getOrNull()
    }
}
