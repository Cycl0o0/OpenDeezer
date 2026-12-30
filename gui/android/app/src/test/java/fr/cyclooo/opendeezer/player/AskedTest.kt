package fr.cyclooo.opendeezer.player

import fr.cyclooo.opendeezer.player.Asked.Kind
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class AskedTest {
    private fun asked(query: String, vararg extras: Pair<String, String>) =
        Asked.from(query, extras.associate { (key, value) -> "android.intent.extra.$key" to value }::get)

    @Test
    fun whatTheAssistantUnderstoodIsUsed() {
        assertEquals(
            Asked(Kind.ARTIST, "Air", "Air"),
            asked("air", "focus" to "vnd.android.cursor.item/artist", "artist" to "Air"),
        )
        assertEquals(
            "the artist tells two albums of one name apart",
            Asked(Kind.ALBUM, "Discovery", "Discovery Daft Punk"),
            asked("discovery by daft punk", "focus" to "vnd.android.cursor.item/album", "album" to "Discovery", "artist" to "Daft Punk"),
        )
        assertEquals(
            Asked(Kind.SONG, "Hello", "Hello Adele"),
            asked("hello adele", "focus" to "vnd.android.cursor.item/audio", "title" to "Hello", "artist" to "Adele"),
        )
        assertEquals(
            Asked(Kind.PLAYLIST, "Evening", "Evening"),
            asked("evening", "focus" to "vnd.android.cursor.item/playlist", "playlist" to "Evening"),
        )
        assertEquals("a genre", Asked(Kind.PLAYLIST, "Jazz", "Jazz"), asked("jazz", "focus" to "vnd.android.cursor.item/genre", "genre" to "Jazz"))
    }

    @Test
    fun withoutThatTheWordsAreUsed() {
        assertEquals(Asked(Kind.ANY, "air", "air"), asked(" air "))
        assertEquals("a focus without its name", Asked(Kind.ARTIST, "air", "air"), asked("air", "focus" to "vnd.android.cursor.item/artist"))
        assertTrue("play music", asked("", "focus" to "vnd.android.cursor.item/*").name.isEmpty())
    }

    @Test
    fun namesAreComparedAsTheyAreSaid() {
        assertEquals("Beyoncé".plain(), "beyonce".plain())
        assertEquals("AC/DC".plain(), "ac dc".plain())
        assertEquals("喜欢的歌曲", "喜欢的歌曲".plain())
        assertNotEquals("Air".plain(), "Aire".plain())
        assertEquals("only signs match nothing", "", "???".plain())
    }
}
