package fr.cyclooo.opendeezer.player

import fr.cyclooo.opendeezer.engine.Engine
import fr.cyclooo.opendeezer.engine.Track
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class MediaPlaceTest {
    private fun track(id: String) = Track(id, "Song $id", 1000, emptyList(), "", "", "", false)

    @Test
    fun idsSurviveTheWayToTheCarAndBack() {
        for (place in listOf(MediaPlace("liked", 0, "7"), MediaPlace("playlists/12", 40, "-3"))) {
            assertEquals(place, MediaPlace.parse(place.mediaId))
        }
        for (bad in listOf("", "liked", "liked|x|7", "liked|1", "a|1|2|3")) assertNull(bad, MediaPlace.parse(bad))
    }

    @Test
    fun aSongIsFoundAgainWhenItsListHasChanged() {
        val place = MediaPlace("liked", 2, "c")
        assertEquals(2, place.find(listOf("a", "b", "c", "c").map(::track)))
        // A new like came first: the row has moved.
        assertEquals(3, place.find(listOf("new", "a", "b", "c").map(::track)))
        assertNull("the song is gone: no other one plays", place.find(listOf("a", "b", "d").map(::track)))
        assertNull(place.find(emptyList()))
    }

    @Test
    fun theSameSongTwiceKeepsItsRow() {
        val rows = listOf("a", "b", "a").map(::track)
        assertEquals(0, MediaPlace("playlists/1", 0, "a").find(rows))
        assertEquals(2, MediaPlace("playlists/1", 2, "a").find(rows))
    }

    @Test
    fun theServiceStaysBetweenTwoSongsAndEndsWithTheQueue() {
        val song = track("1")
        assertFalse(PlayerState().needsService)
        assertTrue(PlayerState(song, Engine.PLAYING).needsService)
        assertTrue(PlayerState(song, Engine.PAUSED).needsService)
        assertTrue("the gap between two songs", PlayerState(song, Engine.STOPPED, queue = listOf(song)).needsService)
        assertFalse(PlayerState(song, Engine.STOPPED).needsService)
        assertFalse(PlayerState(song, Engine.ERROR).needsService)
    }
}
