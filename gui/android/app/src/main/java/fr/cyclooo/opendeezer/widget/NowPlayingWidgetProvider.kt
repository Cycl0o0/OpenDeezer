package fr.cyclooo.opendeezer.widget

import android.app.PendingIntent
import android.appwidget.AppWidgetManager
import android.appwidget.AppWidgetProvider
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.widget.RemoteViews
import fr.cyclooo.opendeezer.OpenDeezerApplication
import fr.cyclooo.opendeezer.R
import fr.cyclooo.opendeezer.player.PlayerController
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.launch

/**
 * Home-screen "now playing" widget: track title, artist, play/pause and next.
 *
 * It is a second remote for the app's single [PlayerController] (owned by
 * [OpenDeezerApplication]), next to the media notification: the buttons call
 * the same controller methods as the in-app player bar, and the widget is
 * redrawn from the controller's state. Declared in the phone/tablet manifest
 * only; Android TV has no widgets.
 */
class NowPlayingWidgetProvider : AppWidgetProvider() {

    override fun onUpdate(context: Context, manager: AppWidgetManager, appWidgetIds: IntArray) {
        // Covers the first widget being placed while the app is already running.
        sync(context)
        manager.updateAppWidget(appWidgetIds, render(context, currentState(context)))
    }

    override fun onDisabled(context: Context) {
        // The last widget was removed: stop mirroring playback into nothing.
        syncJob?.cancel()
        syncJob = null
    }

    override fun onReceive(context: Context, intent: Intent) {
        when (intent.action) {
            NowPlayingWidgetActions.PLAY_PAUSE, NowPlayingWidgetActions.NEXT -> onButton(context, intent.action)
            else -> super.onReceive(context, intent)
        }
    }

    private fun onButton(context: Context, action: String?) {
        val player = player(context) ?: return
        sync(context)
        val state = NowPlayingWidgetState.from(player.state.value)
        when (widgetCommandFor(action, state)) {
            WidgetCommand.PLAY_PAUSE -> player.togglePause()
            WidgetCommand.NEXT -> player.next()
            // The widget was showing something the player no longer has (it can
            // outlive the app process): redraw it from the real state instead.
            null -> updateAll(context, state)
        }
    }

    companion object {
        private const val REQUEST_OPEN_APP = 0
        private const val REQUEST_PLAY_PAUSE = 1
        private const val REQUEST_NEXT = 2

        // Icon alpha (0-255) for the next button when there is no next track.
        private const val ALPHA_ENABLED = 255
        private const val ALPHA_DISABLED = 97

        // Process-lifetime, like the controller it observes. Main.immediate
        // matches the controller's own scope; a redraw is one binder call.
        private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
        private var syncJob: Job? = null

        /**
         * Starts redrawing placed widgets whenever what they show changes.
         * Safe to call repeatedly, and does nothing while no widget is placed,
         * so an install without a widget is unaffected.
         */
        fun sync(context: Context) {
            if (syncJob?.isActive == true) return
            val app = context.applicationContext
            if (widgetIds(app).isEmpty()) return
            val player = player(app) ?: return
            syncJob = scope.launch {
                player.state
                    .map { NowPlayingWidgetState.from(it) }
                    .distinctUntilChanged()
                    .collect { updateAll(app, it) }
            }
        }

        private fun player(context: Context): PlayerController? =
            (context.applicationContext as? OpenDeezerApplication)?.player

        private fun currentState(context: Context): NowPlayingWidgetState =
            player(context)?.let { NowPlayingWidgetState.from(it.state.value) } ?: NowPlayingWidgetState.IDLE

        // Null on devices without the app-widget feature (e.g. Android TV).
        private fun manager(context: Context): AppWidgetManager? =
            context.getSystemService(AppWidgetManager::class.java)

        private fun component(context: Context) = ComponentName(context, NowPlayingWidgetProvider::class.java)

        private fun widgetIds(context: Context): IntArray =
            runCatching { manager(context)?.getAppWidgetIds(component(context)) }.getOrNull() ?: IntArray(0)

        private fun updateAll(context: Context, state: NowPlayingWidgetState) {
            // Best-effort, like the notification: a launcher that is busy or
            // gone must not take playback down with it.
            runCatching { manager(context)?.updateAppWidget(component(context), render(context, state)) }
        }

        /**
         * Builds the full widget for [state]. Every property is set on every
         * call: launchers re-apply updates onto the existing views, so anything
         * left out would keep its previous value.
         */
        private fun render(context: Context, state: NowPlayingWidgetState): RemoteViews {
            val views = RemoteViews(context.packageName, R.layout.widget_now_playing)
            val openApp = openAppIntent(context)

            views.setTextViewText(
                R.id.widget_title,
                if (state.hasTrack) state.title else context.getString(R.string.app_name),
            )
            views.setTextViewText(
                R.id.widget_artist,
                if (state.hasTrack) state.artist else context.getString(R.string.np_nothing_playing),
            )
            views.setOnClickPendingIntent(android.R.id.background, openApp)

            views.setImageViewResource(
                R.id.widget_play_pause,
                if (state.isPlaying) R.drawable.ic_widget_pause else R.drawable.ic_widget_play,
            )
            views.setContentDescription(
                R.id.widget_play_pause,
                context.getString(if (state.isPlaying) R.string.action_pause else R.string.action_play),
            )
            // With nothing loaded there is nothing to resume from here, so play
            // opens the app, where the user picks what to listen to.
            views.setOnClickPendingIntent(
                R.id.widget_play_pause,
                if (state.hasTrack) buttonIntent(context, NowPlayingWidgetActions.PLAY_PAUSE, REQUEST_PLAY_PAUSE) else openApp,
            )

            views.setBoolean(R.id.widget_next, "setEnabled", state.canSkipNext)
            views.setInt(R.id.widget_next, "setImageAlpha", if (state.canSkipNext) ALPHA_ENABLED else ALPHA_DISABLED)
            views.setOnClickPendingIntent(
                R.id.widget_next,
                buttonIntent(context, NowPlayingWidgetActions.NEXT, REQUEST_NEXT),
            )
            return views
        }

        private fun buttonIntent(context: Context, action: String, requestCode: Int): PendingIntent =
            PendingIntent.getBroadcast(
                context,
                requestCode,
                Intent(context, NowPlayingWidgetProvider::class.java).setAction(action),
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
            )

        // Same target as the media notification's content intent.
        private fun openAppIntent(context: Context): PendingIntent? =
            context.packageManager.getLaunchIntentForPackage(context.packageName)?.let {
                PendingIntent.getActivity(
                    context,
                    REQUEST_OPEN_APP,
                    it,
                    PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
                )
            }
    }
}
