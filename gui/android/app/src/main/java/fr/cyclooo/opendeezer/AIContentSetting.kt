package fr.cyclooo.opendeezer

import androidx.compose.runtime.*
import androidx.lifecycle.compose.LifecycleResumeEffect
import fr.cyclooo.opendeezer.engine.Engine
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import org.json.JSONObject

// The State object itself identifies the displayed reply. A buffered click
// cannot be reused when the next read returns an identical Boolean.
internal class FilterState(val message: Int, val enabled: Boolean? = null, val waiting: Boolean = false)

internal class AIContentSetting(
    private val scope: CoroutineScope,
    private val listener: String,
    private val current: () -> Boolean,
    private val send: suspend (String, String, () -> Boolean) -> JSONObject? = Engine::aiContentFilter,
) {
    var state by mutableStateOf<FilterState?>(null)
        private set
    private var request: Job? = null

    fun open() {
        close()
        if (listener.isNotBlank() && current()) submit("read")
    }

    fun close() {
        state = null
        request?.cancel()
        request = null
    }

    fun refresh(shown: FilterState) {
        if (state === shown && !shown.waiting && shown.enabled == null) submit("read")
    }

    fun change(shown: FilterState, enabled: Boolean) {
        if (state !== shown || shown.enabled == null || shown.enabled == enabled) return
        submit(if (enabled) "enable" else "disable")
    }

    private fun submit(action: String) {
        if (!current()) {
            close()
            return
        }
        val read = action == "read"
        val pending = FilterState(if (read) R.string.ai_filter_loading else R.string.ai_filter_saving, waiting = true)
        state = pending
        request = scope.launch {
            val reply = send(listener, action) { state === pending && current() }
            if (state !== pending) return@launch
            if (!current()) {
                state = null
                return@launch
            }
            val status = reply?.optString("status")
            // optBoolean coerces strings and turns an absent value into false.
            val value = reply?.opt("enabled") as? Boolean
            state = when {
                status == "listener" -> null
                status == "rejected" -> FilterState(R.string.ai_filter_rejected)
                status == "ok" && value != null -> FilterState(R.string.ai_filter_account, value)
                status == "different" && value != null -> FilterState(R.string.ai_filter_different, value)
                read -> FilterState(R.string.ai_filter_unavailable)
                else -> FilterState(R.string.ai_filter_unconfirmed)
            }
        }
    }
}

@Composable
internal fun rememberAIContentSetting(vm: AppViewModel): AIContentSetting {
    // Own the request at screen level. A TV LazyColumn can dispose its rows
    // while scrolling and should never refetch or reapply a preference there.
    val scope = rememberCoroutineScope()
    val epoch = vm.listenerEpoch
    val ready = vm.stage == AuthStage.READY && !vm.busy
    val filter = remember(vm, epoch, ready) {
        val owner = if (ready) Engine.libraryListener() else ""
        AIContentSetting(scope, owner, {
            vm.listenerEpoch == epoch && vm.stage == AuthStage.READY && !vm.busy &&
                owner == Engine.libraryListener()
        })
    }
    LifecycleResumeEffect(filter) {
        filter.open()
        onPauseOrDispose { filter.close() }
    }
    return filter
}
