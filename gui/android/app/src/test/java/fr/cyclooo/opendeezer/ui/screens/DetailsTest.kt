package fr.cyclooo.opendeezer.ui.screens

import fr.cyclooo.opendeezer.engine.Album
import fr.cyclooo.opendeezer.engine.Release
import fr.cyclooo.opendeezer.engine.TrackDetails
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Test
import java.util.Locale
import java.util.TimeZone

class DetailsTest {

    private val locale = Locale.getDefault()
    private val zone = TimeZone.getDefault()

    @After
    fun restore() {
        Locale.setDefault(locale)
        TimeZone.setDefault(zone)
    }

    @Test
    fun datesAreWrittenLikeTheLanguageAndKeepTheirDay() {
        for (id in listOf("America/Los_Angeles", "Asia/Tokyo")) {
            TimeZone.setDefault(TimeZone.getTimeZone(id))
            Locale.setDefault(Locale.US)
            assertEquals("March 7, 2001", longDate("2001-03-07"))
            Locale.setDefault(Locale.FRANCE)
            assertEquals("7 mars 2001", longDate("2001-03-07"))
        }
    }

    @Test
    fun aDateThatIsNoneIsLeftAlone() {
        for (day in listOf("", "2001", "2001-13-45")) assertEquals(day, longDate(day))
    }

    @Test
    fun trackNumbersNameTheDiscAfterTheFirst() {
        fun number(track: Int, disc: Int) = trackNumber(TrackDetails(emptyList(), null, track, disc, "", emptyList()))
        assertEquals("3", number(3, 1))
        assertEquals("3", number(3, 0))
        assertEquals("2-3", number(3, 2))
        assertEquals("", number(0, 1))
    }

    @Test
    fun everyReleaseIsInExactlyOneRail() {
        val all = listOf("single", "album", "ep", "compile", "bootleg", "").map { Release(Album(it, it, "", ""), it, "") }
        fun ids(type: String) = all.ofType(type).map { it.album.id }
        assertEquals(listOf("album", "bootleg", ""), ids("album"))
        assertEquals(listOf("ep"), ids("ep"))
        assertEquals(listOf("single"), ids("single"))
        assertEquals(listOf("compile"), ids("compile"))
    }
}
