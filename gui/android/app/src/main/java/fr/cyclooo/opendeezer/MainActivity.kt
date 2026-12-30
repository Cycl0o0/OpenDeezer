package fr.cyclooo.opendeezer

import android.Manifest
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.lifecycle.viewmodel.compose.viewModel
import fr.cyclooo.opendeezer.data.Prefs
import fr.cyclooo.opendeezer.engine.Engine
import fr.cyclooo.opendeezer.player.PlaybackService
import fr.cyclooo.opendeezer.ui.LocalFoldState
import fr.cyclooo.opendeezer.ui.rememberFoldState
import fr.cyclooo.opendeezer.ui.theme.LocalMaterialYou
import fr.cyclooo.opendeezer.ui.theme.MaterialYouState
import fr.cyclooo.opendeezer.ui.theme.OpenDeezerTheme
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch

class MainActivity : ComponentActivity() {
    private val pendingLink = mutableStateOf<String?>(null)

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        // A restored activity already handled this view. Reading it again would
        // play the track a second time.
        if (savedInstanceState == null) pendingLink.value = intent?.dataString
        // Android 13+: the playback service's media notification needs this.
        if (Build.VERSION.SDK_INT >= 33 &&
            checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED
        ) {
            registerForActivityResult(ActivityResultContracts.RequestPermission()) {}
                .launch(Manifest.permission.POST_NOTIFICATIONS)
        }
        setContent {
            val prefs = remember { Prefs(this@MainActivity) }
            // Opt-in Material You: read the saved choice, and let the Settings
            // switch flip it live (updates the pref + this state → theme recomposes).
            var dynamicColor by remember { mutableStateOf(prefs.materialYou) }
            OpenDeezerTheme(dynamicColor = dynamicColor) {
                Surface(
                    modifier = Modifier.fillMaxSize(),
                    color = MaterialTheme.colorScheme.background,
                ) {
                    val vm: AppViewModel = viewModel()
                    // Foldable posture (tabletop/book) drives the optional split
                    // layouts; flat devices keep the classic single-pane UI.
                    CompositionLocalProvider(
                        LocalFoldState provides rememberFoldState(this),
                        LocalMaterialYou provides MaterialYouState(enabled = dynamicColor) { v ->
                            prefs.materialYou = v
                            dynamicColor = v
                        },
                    ) {
                        OpenDeezerApp(vm, pendingLink.value) {
                            pendingLink.value = null
                            intent?.data = null
                        }
                    }
                }
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        pendingLink.value = intent.dataString
    }

    override fun onStart() {
        super.onStart()
        PlaybackService.noteActivityStarted(this)
    }

    override fun onStop() {
        PlaybackService.noteActivityStopped()
        super.onStop()
        // Persist the current listener's queue when the app leaves the
        // foreground. The engine keeps the previous session if nothing played.
        if (runCatching { Engine.loggedIn() }.getOrDefault(false)) {
            CoroutineScope(Dispatchers.IO).launch { Engine.saveSession() }
        }
    }
}
