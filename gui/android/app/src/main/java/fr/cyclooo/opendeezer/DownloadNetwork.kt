package fr.cyclooo.opendeezer

import android.app.Application
import android.os.Build
import android.content.res.Configuration
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import fr.cyclooo.opendeezer.data.Prefs
import fr.cyclooo.opendeezer.engine.Engine
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull

internal data class DataPreferences(val wifi: Int, val mobile: Int, val wifiOnly: Boolean)

internal data class DataPath(
    val online: Boolean = false,
    val wifi: Boolean = false,
    val ethernet: Boolean = false,
    val cellular: Boolean = false,
    val metered: Boolean = true,
) {
    // A VPN can advertise multiple transports. An ambiguous Wi-Fi/cellular
    // path must not inherit Wi-Fi permission from just one of them.
    val local get() = online && !cellular && (wifi || ethernet)

    fun allowed(settings: DataPreferences, tv: Boolean): Boolean =
        online && (!settings.wifiOnly || local && (wifi || tv))

    fun quality(settings: DataPreferences, tv: Boolean): Int =
        if (tv || local) settings.wifi else settings.mobile
}

internal class MeteredRequest(val name: String, val permit: DownloadPermit) {
    val result = CompletableDeferred<Boolean>()
}

internal data class DownloadPermit(val owner: String, val epoch: Long, val revision: Long, val localOnly: Boolean, val pin: Boolean) {
    // When blocked, only the native cache-hit path may run. A later policy
    // change cannot turn this permission into a network request.
    val denied get() = localOnly && !pin
}

// One monitor for the process. Playback and exports outlive activities.
// Default-network callbacks are ordered. Use their actual capabilities even
// during short transitions, and ignore late loss of the previous default.
internal object DownloadNetwork {
    private lateinit var manager: ConnectivityManager
    private lateinit var prefs: Prefs
    private var television = false
    private var watching = false
    private val _settings = MutableStateFlow(DataPreferences(0, 0, false))
    private var lastMetered = true
    private val _approval = MutableStateFlow<MeteredRequest?>(null)
    val settings = _settings.asStateFlow()
    val approval = _approval.asStateFlow()

    private var observed: Network? = null
    private var active: Network? = null
    private var epoch = 0L
    private var revision = 0L
    private var allowed = false
    private var session = 0L

    private val callback = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network: Network) {
            synchronized(this@DownloadNetwork) {
                observed = network
                if (active != network) publish(network, DataPath())
            }
            // On API 24/25 a capabilities notification need not follow onAvailable.
            if (Build.VERSION.SDK_INT < 26) fallback.execute { sync() }
        }

        override fun onCapabilitiesChanged(network: Network, caps: NetworkCapabilities) {
            synchronized(this@DownloadNetwork) {
                if (observed == network) publish(network, classify(caps))
            }
        }

        override fun onLost(network: Network) {
            synchronized(this@DownloadNetwork) {
                if (network == observed) observed = null
                if (network == active) publish(null, DataPath())
            }
        }
    }

    private val fallback by lazy { java.util.concurrent.Executors.newSingleThreadExecutor() }

    @Synchronized
    fun install(app: Application) {
        revision = Engine.setDownloadNetwork(false, true, false)
        prefs = Prefs(app)
        _settings.value = prefs.dataPreferences()
        television = app.resources.configuration.uiMode and Configuration.UI_MODE_TYPE_MASK ==
            Configuration.UI_MODE_TYPE_TELEVISION
        manager = app.getSystemService(Application.CONNECTIVITY_SERVICE) as ConnectivityManager
        watching = runCatching { manager.registerDefaultNetworkCallback(callback) }.isSuccess
        sync()
    }

    private fun classify(caps: NetworkCapabilities): DataPath = DataPath(
        online = caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET),
        wifi = caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI),
        ethernet = caps.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET),
        cellular = caps.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR),
        metered = !caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_METERED),
    )

    // Only startup, preflight and preference changes query the active path.
    // Never call synchronous ConnectivityManager getters from a network callback.
    @Synchronized
    fun sync(): DataPath {
        if (!watching) return publish(null, DataPath())
        val network = runCatching { manager.activeNetwork }.getOrNull()
        val path = network?.let {
            runCatching {
                val caps = manager.getNetworkCapabilities(it) ?: return@runCatching null
                if (it == manager.activeNetwork) classify(caps) else null
            }.getOrNull()
        }
        return publish(network, path ?: DataPath())
    }

    private fun publish(network: Network?, route: DataPath): DataPath {
        val choice = _settings.value
        val permitted = route.allowed(choice, television)
        val routeChanged = network != active
        if (routeChanged || permitted != allowed || route.metered != lastMetered) {
            invalidate()
        }
        active = network
        allowed = permitted
        revision = Engine.setDownloadNetwork(permitted, route.metered, routeChanged)
        // SetQuality changes future resolutions only. Never restart playback
        // or clear the song already prepared for the next transition.
        Engine.setQuality(route.quality(choice, television))
        lastMetered = route.metered
        return route
    }

    @Synchronized
    fun update(wifi: Int? = null, mobile: Int? = null, wifiOnly: Boolean? = null) {
        val current = _settings.value
        val choice = DataPreferences(wifi ?: current.wifi, mobile ?: current.mobile, wifiOnly ?: current.wifiOnly)
        prefs.saveDataPreferences(choice)
        _settings.value = choice
        sync()
    }

    @Synchronized
    fun answer(prompt: MeteredRequest, approved: Boolean) {
        if (_approval.value !== prompt) return
        _approval.value = null
        prompt.result.complete(approved && allowed && prompt.permit.epoch == epoch && prompt.permit.revision == revision &&
            prompt.permit.owner == Engine.libraryListener())
    }

    @Synchronized
    fun dismiss() {
        session++
        invalidate()
    }

    private fun invalidate() {
        epoch++
        _approval.value?.let { answer(it, false) }
    }

    // The export API has no estimate. Ask before every potentially billable
    // export, including single lossless songs. Do not fetch extra metadata.
    suspend fun permission(name: String, pin: Boolean = false, expected: String? = null): DownloadPermit? {
        val generation = synchronized(this) { session }
        val owner = Engine.libraryListener()
        if (owner.isBlank() || expected != null && expected != owner) return null
        val prompt = withContext(Dispatchers.IO) {
            synchronized(this@DownloadNetwork) {
                val route = sync()
                if (generation != session || owner != Engine.libraryListener()) return@synchronized null
                val ticket = DownloadPermit(owner, epoch, revision, !allowed, pin)
                val offer = MeteredRequest(name, ticket)
                if (allowed && route.metered) {
                    _approval.value?.let { answer(it, false) }
                    _approval.value = offer
                } else {
                    offer.result.complete(true)
                }
                offer
            }
        } ?: return null
        return try {
            if (withTimeoutOrNull(90_000) { prompt.result.await() } == true) prompt.permit else null
        } finally {
            answer(prompt, false)
        }
    }

    // On the engine worker, after staging and immediately before the native call.
    @Synchronized
    fun current(permit: DownloadPermit): Boolean {
        sync()
        return !permit.denied && permit.epoch == epoch && permit.revision == revision && permit.owner == Engine.libraryListener() &&
            if (permit.localOnly) !allowed && permit.pin else allowed
    }
}
