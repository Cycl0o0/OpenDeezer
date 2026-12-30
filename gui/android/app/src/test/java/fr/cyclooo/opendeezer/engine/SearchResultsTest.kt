package fr.cyclooo.opendeezer.engine

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class SearchResultsTest {

    private fun albums(vararg ids: String, next: Map<String, Int> = emptyMap()) =
        SearchResults.EMPTY.copy(albums = ids.map { Album(it, "Album $it", "", "") }, next = next)

    @Test
    fun aPageThatRepeatsResultsAddsOnlyTheNewOnes() {
        val both = albums("1", "2", next = mapOf("album" to 20)) + albums("2", "3", "3", next = mapOf("album" to 120))
        assertEquals(listOf("1", "2", "3"), both.albums.map { it.id })
        assertEquals(mapOf("album" to 120), both.next)
    }

    @Test
    fun aPageWithNothingNewIsNotTheEndUnlessNothingFollows() {
        val first = albums("1", next = mapOf("album" to 20))
        assertEquals(120, (first + albums("1", next = mapOf("album" to 120))).next["album"])
        assertTrue((first + albums("1")).next.isEmpty())
    }

    @Test
    fun oneTypeLeavesTheOthersOut() {
        val podcast = Podcast("1", "Podcast", "", "", 3)
        val all = albums("1", next = mapOf("album" to 20, "podcast" to 5)).copy(podcasts = listOf(podcast))
        val podcasts = all.only("podcast")
        assertTrue(podcasts.albums.isEmpty())
        assertEquals(listOf(podcast), podcasts.podcasts)
        assertEquals(mapOf("podcast" to 5), podcasts.next)
    }
}
