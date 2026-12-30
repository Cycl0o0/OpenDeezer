package fr.cyclooo.opendeezer.tv

import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.lifecycle.viewmodel.compose.viewModel
import fr.cyclooo.opendeezer.AppViewModel
import fr.cyclooo.opendeezer.engine.Engine
import fr.cyclooo.opendeezer.player.PlaybackService
import fr.cyclooo.opendeezer.ui.theme.OpenDeezerTheme
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch

/**
 * Android TV entry point. Reuses the shared [AppViewModel] / engine / player and
 * renders a D-pad-driven, 10-foot Compose UI ([TvApp]) instead of the touch app.
 */
class TvActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContent {
            // Android TV has no light mode to follow; see tv/res/values/themes.xml.
            OpenDeezerTheme(darkTheme = true) {
                val vm: AppViewModel = viewModel()
                TvApp(vm)
            }
        }
    }

    override fun onStart() {
        super.onStart()
        PlaybackService.noteActivityStarted(this)
    }

    override fun onStop() {
        PlaybackService.noteActivityStopped()
        super.onStop()
        if (runCatching { Engine.loggedIn() }.getOrDefault(false)) {
            CoroutineScope(Dispatchers.IO).launch { Engine.saveSession() }
        }
    }
}
