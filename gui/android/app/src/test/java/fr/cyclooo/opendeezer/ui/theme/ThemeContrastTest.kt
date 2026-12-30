package fr.cyclooo.opendeezer.ui.theme

import androidx.compose.material3.ColorScheme
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.luminance
import org.junit.Assert.assertTrue
import org.junit.Test

/** Both built-in schemes keep text at WCAG AA (4.5:1), the purple accent included. */
class ThemeContrastTest {

    private fun contrast(a: Color, b: Color): Float {
        val (hi, lo) = listOf(a.luminance(), b.luminance()).sortedDescending()
        return (hi + 0.05f) / (lo + 0.05f)
    }

    private fun check(name: String, c: ColorScheme) {
        val surfaces = mapOf(
            "background" to c.background,
            "surface" to c.surface,
            "surfaceContainer" to c.surfaceContainer,
            "surfaceContainerHigh" to c.surfaceContainerHigh,
            "surfaceContainerHighest" to c.surfaceContainerHighest,
        )
        val texts = mapOf(
            "onSurface" to c.onSurface,
            "onSurfaceVariant" to c.onSurfaceVariant,
            "primary" to c.primary,
        )
        val pairs = surfaces.flatMap { (s, bg) -> texts.map { (t, fg) -> Triple("$t on $s", fg, bg) } } +
            listOf(
                Triple("onPrimary on primary", c.onPrimary, c.primary),
                Triple("onPrimaryContainer on primaryContainer", c.onPrimaryContainer, c.primaryContainer),
                Triple("onSurfaceVariant on surfaceVariant", c.onSurfaceVariant, c.surfaceVariant),
            )
        for ((pair, fg, bg) in pairs) {
            val ratio = contrast(fg, bg)
            assertTrue("$name: $pair is %.2f:1".format(ratio), ratio >= 4.5f)
        }
    }

    @Test
    fun darkSchemeIsReadable() = check("dark", DarkColors)

    @Test
    fun lightSchemeIsReadable() = check("light", LightColors)
}
