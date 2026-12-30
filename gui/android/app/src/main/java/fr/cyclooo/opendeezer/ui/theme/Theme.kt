package fr.cyclooo.opendeezer.ui.theme

import android.app.Activity
import android.graphics.Color as AndroidColor
import android.os.Build
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Typography
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.dynamicDarkColorScheme
import androidx.compose.material3.dynamicLightColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalView
import androidx.core.view.WindowCompat

// Deezer's #A238FF is an accent here, never a background. On its own it reaches
// only 4.1:1 on the dark surface and 4.4:1 on the light one, so each scheme uses
// the nearest tone of the same hue that stays above 4.5:1 as text.
internal val DarkColors = darkColorScheme(
    primary = Color(0xFFC08BFF),
    onPrimary = Color(0xFF2B0052),
    primaryContainer = Color(0xFF5B1FA0),
    onPrimaryContainer = Color(0xFFEBDDFF),
    inversePrimary = Color(0xFF7B1FD6),
    background = Color(0xFF0B0B0F),
    onBackground = Color(0xFFEDEDF2),
    surface = Color(0xFF121216),
    onSurface = Color(0xFFEDEDF2),
    surfaceVariant = Color(0xFF1E1E26),
    onSurfaceVariant = Color(0xFFB6B6C2),
    surfaceTint = Color(0xFFC08BFF),
    surfaceContainerLowest = Color(0xFF0B0B0F),
    surfaceContainerLow = Color(0xFF17171C),
    surfaceContainer = Color(0xFF1B1B21),
    surfaceContainerHigh = Color(0xFF24242B),
    surfaceContainerHighest = Color(0xFF2E2E36),
    outline = Color(0xFF8C8C98),
    outlineVariant = Color(0xFF3A3A44),
)

internal val LightColors = lightColorScheme(
    primary = Color(0xFF7B1FD6),
    onPrimary = Color.White,
    primaryContainer = Color(0xFFEBDDFF),
    onPrimaryContainer = Color(0xFF2B0052),
    inversePrimary = Color(0xFFC08BFF),
    background = Color(0xFFFAFAFC),
    onBackground = Color(0xFF17171B),
    surface = Color(0xFFFAFAFC),
    onSurface = Color(0xFF17171B),
    surfaceVariant = Color(0xFFECECF1),
    onSurfaceVariant = Color(0xFF55555F),
    surfaceTint = Color(0xFF7B1FD6),
    surfaceContainerLowest = Color.White,
    surfaceContainerLow = Color(0xFFF4F4F7),
    surfaceContainer = Color(0xFFEFEFF3),
    surfaceContainerHigh = Color(0xFFE9E9EE),
    surfaceContainerHighest = Color(0xFFE3E3E9),
    outline = Color(0xFF757580),
    outlineVariant = Color(0xFFD0D0D8),
)

/** Whether Material You dynamic color is even possible on this device (API 31+). */
val materialYouSupported: Boolean get() = Build.VERSION.SDK_INT >= Build.VERSION_CODES.S

/**
 * Material You availability + current toggle, provided from the Activity so a
 * Settings switch can flip the theme live. [enabled] has no effect when
 * [materialYouSupported] is false.
 */
data class MaterialYouState(
    val enabled: Boolean = false,
    val set: (Boolean) -> Unit = {},
)

val LocalMaterialYou = staticCompositionLocalOf { MaterialYouState() }

/**
 * The app theme. [darkTheme] follows the system's light/dark setting; only the TV
 * app overrides it. [dynamicColor] swaps the Deezer accent for the wallpaper
 * colors of Material You (Android 12+), in the same light or dark mode.
 */
@Composable
fun OpenDeezerTheme(
    darkTheme: Boolean = isSystemInDarkTheme(),
    dynamicColor: Boolean = false,
    content: @Composable () -> Unit,
) {
    val context = LocalContext.current
    val colorScheme = when {
        dynamicColor && materialYouSupported ->
            if (darkTheme) dynamicDarkColorScheme(context) else dynamicLightColorScheme(context)
        darkTheme -> DarkColors
        else -> LightColors
    }
    SystemBarIcons(darkTheme)
    MaterialTheme(
        colorScheme = colorScheme,
        typography = Typography(),
        content = content,
    )
}

/**
 * Keeps the status and navigation bar icons readable over the app's own
 * background. Done here and not only in themes.xml because the activities handle
 * uiMode changes themselves, so a theme switch never recreates the window.
 */
@Composable
private fun SystemBarIcons(darkTheme: Boolean) {
    val view = LocalView.current
    if (view.isInEditMode) return
    SideEffect {
        val window = (view.context as? Activity)?.window ?: return@SideEffect
        WindowCompat.getInsetsController(window, view).apply {
            isAppearanceLightStatusBars = !darkTheme
            isAppearanceLightNavigationBars = !darkTheme
        }
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) {
            // Android 7 has no dark navigation icons: put a scrim behind the white ones.
            @Suppress("DEPRECATION")
            window.navigationBarColor = if (darkTheme) AndroidColor.TRANSPARENT else 0x66000000
        }
    }
}
