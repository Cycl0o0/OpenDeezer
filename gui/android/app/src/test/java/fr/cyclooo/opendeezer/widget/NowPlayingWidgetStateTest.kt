package fr.cyclooo.opendeezer.widget

import fr.cyclooo.opendeezer.engine.Engine
import fr.cyclooo.opendeezer.engine.Track
import fr.cyclooo.opendeezer.player.PlayerState
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class NowPlayingWidgetStateTest {

    private fun track(id: String, name: String = "Song $id", artist: String = "Artist $id") = Track(
        id = id,
        name = name,
        durationMs = 180_000L,
        artists = emptyList(),
        artistLine = artist,
        albumName = "Album",
        artworkUrl = "",
        explicit = false,
    )

    private fun playing(queue: List<Track>, index: Int, state: Int = Engine.PLAYING) = PlayerState(
        current = queue[index],
        state = state,
        queue = queue,
        index = index,
    )

    @Test
    fun emptyPlayerIsIdle() {
        assertEquals(NowPlayingWidgetState.IDLE, NowPlayingWidgetState.from(PlayerState()))
        assertFalse(NowPlayingWidgetState.IDLE.hasTrack)
    }

    @Test
    fun showsTitleAndArtistOfCurrentTrack() {
        val queue = listOf(track("1", name = "First song", artist = "Some artist"), track("2"))
        val widget = NowPlayingWidgetState.from(playing(queue, 0))

        assertTrue(widget.hasTrack)
        assertEquals("First song", widget.title)
        assertEquals("Some artist", widget.artist)
    }

    @Test
    fun onlyThePlayingStateOffersPause() {
        val queue = listOf(track("1"))

        assertTrue(NowPlayingWidgetState.from(playing(queue, 0, Engine.PLAYING)).isPlaying)
        for (state in listOf(Engine.PAUSED, Engine.LOADING, Engine.STOPPED, Engine.ERROR)) {
            assertFalse("state $state", NowPlayingWidgetState.from(playing(queue, 0, state)).isPlaying)
        }
    }

    @Test
    fun nextFollowsTheQueue() {
        val queue = listOf(track("1"), track("2"))

        assertTrue(NowPlayingWidgetState.from(playing(queue, 0)).canSkipNext)
        assertFalse(NowPlayingWidgetState.from(playing(queue, 1)).canSkipNext)
        // Repeat-all wraps past the last track, so next stays available there.
        assertTrue(NowPlayingWidgetState.from(playing(queue, 1).copy(repeatMode = 1)).canSkipNext)
    }

    @Test
    fun positionTicksDoNotChangeTheWidget() {
        val queue = listOf(track("1"), track("2"))
        val before = playing(queue, 0).copy(positionMs = 1_000L, durationMs = 180_000L)
        val after = before.copy(positionMs = 1_500L, volume = 0.5)

        assertEquals(NowPlayingWidgetState.from(before), NowPlayingWidgetState.from(after))
    }

    @Test
    fun trackOrPlaybackChangeChangesTheWidget() {
        val queue = listOf(track("1"), track("2"))
        val first = NowPlayingWidgetState.from(playing(queue, 0))

        assertFalse(first == NowPlayingWidgetState.from(playing(queue, 1)))
        assertFalse(first == NowPlayingWidgetState.from(playing(queue, 0, Engine.PAUSED)))
    }

    @Test
    fun buttonsRunTheirCommandWhileATrackIsLoaded() {
        val widget = NowPlayingWidgetState.from(playing(listOf(track("1"), track("2")), 0))

        assertEquals(WidgetCommand.PLAY_PAUSE, widgetCommandFor(NowPlayingWidgetActions.PLAY_PAUSE, widget))
        assertEquals(WidgetCommand.NEXT, widgetCommandFor(NowPlayingWidgetActions.NEXT, widget))
    }

    @Test
    fun nextIsIgnoredAtTheEndOfTheQueue() {
        val widget = NowPlayingWidgetState.from(playing(listOf(track("1")), 0))

        assertEquals(WidgetCommand.PLAY_PAUSE, widgetCommandFor(NowPlayingWidgetActions.PLAY_PAUSE, widget))
        assertNull(widgetCommandFor(NowPlayingWidgetActions.NEXT, widget))
    }

    @Test
    fun buttonsAreIgnoredWhenNothingIsLoaded() {
        assertNull(widgetCommandFor(NowPlayingWidgetActions.PLAY_PAUSE, NowPlayingWidgetState.IDLE))
        assertNull(widgetCommandFor(NowPlayingWidgetActions.NEXT, NowPlayingWidgetState.IDLE))
    }

    @Test
    fun unknownActionsAreIgnored() {
        val widget = NowPlayingWidgetState.from(playing(listOf(track("1"), track("2")), 0))

        assertNull(widgetCommandFor(null, widget))
        assertNull(widgetCommandFor("android.appwidget.action.APPWIDGET_UPDATE", widget))
    }
}
