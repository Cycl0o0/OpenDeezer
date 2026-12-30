package fr.cyclooo.opendeezer.widget

import android.app.PendingIntent
import android.graphics.drawable.Icon
import android.os.Build
import android.service.quicksettings.Tile
import android.service.quicksettings.TileService
import fr.cyclooo.opendeezer.OpenDeezerApplication
import fr.cyclooo.opendeezer.R
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.launch

/**
 * Quick Settings tile: names the song, pauses it and resumes it. With nothing
 * loaded it opens the app, like the play button of the home-screen widget.
 * Declared in the phone/tablet manifest only.
 */
class PlaybackTileService : TileService() {

    private var drawing: Job? = null

    private val player get() = (application as? OpenDeezerApplication)?.player

    // The system listens only while the tile can be seen.
    override fun onStartListening() {
        val player = player ?: return
        drawing?.cancel()
        drawing = CoroutineScope(Dispatchers.Main.immediate).launch {
            player.state.map { NowPlayingWidgetState.from(it) }.distinctUntilChanged().collect(::draw)
        }
    }

    override fun onStopListening() {
        drawing?.cancel()
        drawing = null
    }

    override fun onDestroy() {
        onStopListening()
        super.onDestroy()
    }

    override fun onClick() {
        val player = player
        when {
            player?.state?.value?.current != null -> player.togglePause()
            isLocked -> unlockAndRun(::openApp)
            else -> openApp()
        }
    }

    private fun draw(state: NowPlayingWidgetState) {
        val tile = qsTile ?: return
        tile.state = if (state.isPlaying) Tile.STATE_ACTIVE else Tile.STATE_INACTIVE
        tile.icon = Icon.createWithResource(this, if (state.isPlaying) R.drawable.ic_widget_pause else R.drawable.ic_widget_play)
        val app = getString(R.string.app_name)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            tile.label = app
            tile.subtitle = if (state.hasTrack) state.title else getString(R.string.np_nothing_playing)
        } else {
            tile.label = if (state.hasTrack) state.title else app
        }
        tile.updateTile()
    }

    private fun openApp() {
        val intent = packageManager.getLaunchIntentForPackage(packageName) ?: return
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
            startActivityAndCollapse(PendingIntent.getActivity(this, 0, intent, PendingIntent.FLAG_IMMUTABLE))
        } else {
            @Suppress("DEPRECATION", "StartActivityAndCollapseDeprecated") // the other one is new in 34
            startActivityAndCollapse(intent)
        }
    }
}
