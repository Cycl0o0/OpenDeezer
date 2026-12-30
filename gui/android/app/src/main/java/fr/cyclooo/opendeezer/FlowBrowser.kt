package fr.cyclooo.opendeezer

import androidx.compose.runtime.*
import fr.cyclooo.opendeezer.engine.*
import fr.cyclooo.opendeezer.player.PlayerController
import org.json.JSONObject

/** All visible commands are bound to the exact page that supplied the row. */
internal class FlowBrowser(
    private val player: PlayerController,
    private val listener: String,
) {
    var page by mutableStateOf<FlowMix?>(null)
        private set
    var discovering by mutableStateOf(false)
        private set
    var loading by mutableStateOf(false)
        private set
    var working by mutableStateOf(false)
        private set
    var review by mutableStateOf<MixReview?>(null)
        private set
    var notice by mutableStateOf<Int?>(null)
        private set
    var proposal by mutableStateOf<MixChange?>(null)
        private set
    private var alive = true
    private var revision = 0
    private var opening = 0

    val controlsEnabled get() = enabled && !discovering
    val enabled get() = alive && !loading && !working && proposal == null
    private fun owns(mix: FlowMix) = alive && page === mix && mix.current

    fun dispose() {
        alive = false
        revision++
        page?.let(player::closePreview)
    }

    fun open(from: FlowMix? = null, choice: MixChoice? = null) {
        if (!enabled || from !== page || choice != null && from?.choices?.contains(choice) != true) return
        val ticket = ++opening
        val command = if (choice == null) JSONObject().put("action", "start") else {
            JSONObject().put("action", "tune").put("handle", from!!.handle).put("tuner", choice.id)
        }
        discovering = false
        loading = true
        review = null
        notice = null
        page = null
        player.mixTask {
            val reply = player.openMix {
                if (alive && opening == ticket) Engine.flowSession(listener, command) else null
            }
            from?.let(player::closePreview)
            val rows = Json.tracks(reply?.toString())
            val opened = reply?.optString("handle")?.takeIf { it.isNotBlank() }?.let {
                FlowMix(listener, it, choice?.title.orEmpty(), rows)
            }
            if (!alive || ticket != opening) {
                opened?.let(player::closePreview)
                return@mixTask
            }
            loading = false
            if (opened == null || reply.optString("status") != "ok" || rows.isEmpty() || !opened.current) {
                opened?.let(player::closePreview)
                notice = if (reply?.optString("status") == "empty") R.string.mix_empty else R.string.mix_read_failed
                return@mixTask
            }
            page = opened
            discover(opened)
        }
    }

    fun discover(mix: FlowMix) {
        if (!owns(mix) || !enabled || discovering) return
        discovering = true
        val request = ++revision
        player.mixTask {
            val complete = mix.discover()
            if (owns(mix) && request == revision) {
                discovering = false
                if (!complete && notice == null) notice = R.string.mix_options_failed
            }
        }
    }

    fun play(mix: FlowMix, at: Int) {
        if (!owns(mix) || !enabled) return
        if (Engine.connectedDevice().isNotBlank()) {
            notice = R.string.mix_local
            return
        }
        working = true
        notice = null
        player.playMix(mix, at) { ok ->
            if (!alive || page !== mix) {
                player.closePreview(mix)
                return@playMix
            }
            working = false
            if (!ok) notice = R.string.mix_reopen
        }
    }

    fun inspect(mix: FlowMix, choice: MixChoice) {
        if (!owns(mix) || !controlsEnabled || !mix.choices.contains(choice)) return
        notice = null
        working = true
        val ticket = ++revision
        player.mixTask {
            val reply = mix.send("settings") { put("tuner", choice.id) }
            if (!owns(mix)) return@mixTask
            working = false
            if (ticket != revision) return@mixTask
            review = runCatching {
                if (reply?.optString("status") == "ok") MixReview(choice, reply.getJSONObject("settings")) else null
            }.getOrNull()
            if (review == null) notice = R.string.mix_options_failed
        }
    }

    fun dismissReview() {
        review = null
        revision++
    }

    fun propose(mix: FlowMix, track: Track? = null, settings: MixReview? = null) {
        if (!owns(mix) || !controlsEnabled) return
        if (settings != null && (review !== settings || !settings.canReset)) return
        if (track != null && mix.rows.none { it.id == track.id }) return
        if ((track == null) == (settings == null)) return
        proposal = MixChange(mix, track, settings)
    }

    fun cancel(change: MixChange) {
        if (proposal === change) proposal = null
    }

    fun confirm(change: MixChange, block: Boolean = false) {
        val mix = change.mix
        if (proposal !== change || !owns(mix) || working || loading || discovering) return
        val snapshot = change.settings
        if (snapshot != null && review !== snapshot) return
        proposal = null
        review = null
        notice = null
        working = true
        revision++
        player.mixTask {
            val reply = if (snapshot != null) {
                mix.send("reset") { put("tuner", snapshot.choice.id); put("confirmed", true) }
            } else {
                mix.send(if (block) "ban" else "allow") {
                    put("track", change.track!!.id)
                    put("confirmed", true)
                }
            }
            if (!owns(mix)) return@mixTask
            working = false
            notice = if (reply?.optString("status") == "ok") R.string.mix_saved else R.string.mix_unconfirmed
        }
    }
}

internal class MixChange(val mix: FlowMix, val track: Track?, val settings: MixReview?)

@Composable
internal fun rememberFlowBrowser(player: PlayerController): FlowBrowser {
    val library = LocalLibrary.current
    val browser = remember(library, player) { FlowBrowser(player, library.listener) }
    DisposableEffect(browser) {
        browser.open()
        onDispose { browser.dispose() }
    }
    return browser
}
