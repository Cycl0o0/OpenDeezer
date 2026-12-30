package fr.cyclooo.opendeezer.widget

import fr.cyclooo.opendeezer.engine.Engine
import fr.cyclooo.opendeezer.player.PlayerState

/**
 * What the home-screen widget shows, reduced from [PlayerState].
 *
 * The controller republishes its state on every ~500 ms poll (the position
 * moves), so the widget compares these instead: two states that would draw the
 * same widget are equal, and only a real change reaches the launcher. Holds no
 * Android types so the mapping can be unit-tested on the JVM.
 */
data class NowPlayingWidgetState(
    val title: String,
    val artist: String,
    val hasTrack: Boolean,
    val isPlaying: Boolean,
    val canSkipNext: Boolean,
) {
    companion object {
        /** Nothing is loaded: the widget shows its placeholder and opens the app. */
        val IDLE = NowPlayingWidgetState(
            title = "",
            artist = "",
            hasTrack = false,
            isPlaying = false,
            canSkipNext = false,
        )

        fun from(state: PlayerState): NowPlayingWidgetState {
            val track = state.current ?: return IDLE
            return NowPlayingWidgetState(
                title = track.name,
                artist = track.artistLine,
                hasTrack = true,
                // Same rule as the in-app player bar: pause is only offered
                // while audio is actually playing.
                isPlaying = state.state == Engine.PLAYING,
                canSkipNext = state.hasNext,
            )
        }
    }
}

/** A transport command a widget button can send. */
enum class WidgetCommand { PLAY_PAUSE, NEXT }

/**
 * Resolves a widget button broadcast to the command it should run, or null when
 * it should be ignored. A widget can outlive the app process, so a button may
 * arrive when nothing is loaded any more, and "next" may arrive at the end of
 * the queue.
 */
fun widgetCommandFor(action: String?, state: NowPlayingWidgetState): WidgetCommand? = when {
    !state.hasTrack -> null
    action == NowPlayingWidgetActions.PLAY_PAUSE -> WidgetCommand.PLAY_PAUSE
    action == NowPlayingWidgetActions.NEXT && state.canSkipNext -> WidgetCommand.NEXT
    else -> null
}

/** Broadcast actions carried by the widget's button PendingIntents. */
object NowPlayingWidgetActions {
    const val PLAY_PAUSE = "fr.cyclooo.opendeezer.widget.PLAY_PAUSE"
    const val NEXT = "fr.cyclooo.opendeezer.widget.NEXT"
}
