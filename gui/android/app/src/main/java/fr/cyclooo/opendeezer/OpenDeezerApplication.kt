package fr.cyclooo.opendeezer

import android.app.Application
import fr.cyclooo.opendeezer.data.Prefs
import fr.cyclooo.opendeezer.engine.Engine
import fr.cyclooo.opendeezer.player.DownloadStore
import fr.cyclooo.opendeezer.player.PlaybackService
import fr.cyclooo.opendeezer.player.PlayerController
import fr.cyclooo.opendeezer.widget.NowPlayingWidgetProvider
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import odmobile.Odmobile

/**
 * Owns the single [PlayerController] on an application-lifetime scope.
 *
 * A controller tied to the Activity's viewModelScope dies the moment the
 * ViewModel is cleared (e.g. the task is swiped from recents) while the
 * foreground [fr.cyclooo.opendeezer.player.PlaybackService] keeps the in-process
 * Go engine rendering audio — leaving zombie playback that nothing drives and
 * that a later stopPlayback() (launched on the dead scope) can't reach. Owning
 * the controller here keeps one instance whose poll loop always matches the
 * engine and whose stop always runs, for the life of the process.
 */
class OpenDeezerApplication : Application() {

    // Main.immediate mirrors the service scope; the controller drives Compose
    // StateFlows and only hops to Dispatchers.IO for engine calls.
    private val appScope: CoroutineScope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)

    // The playback service runs while a track is loaded, so that audio survives
    // backgrounding and the lock screen has controls. A rejected start stays pending
    // and is retried when an activity starts again, not on every poll.
    val player: PlayerController by lazy {
        PlayerController(appScope).also { player ->
            appScope.launch { player.state.collect { PlaybackService.noteWanted(this@OpenDeezerApplication, it.needsService) } }
        }
    }

    internal val fileDownloads by lazy { ExportRegistry(appScope, DownloadStore(this), player) }

    private val signingIn = Mutex()

    /** The last sign-out. It outlives the window that asked for it, and every login waits for it. */
    var signingOut: Job? = null

    override fun onCreate() {
        super.onCreate()
        // Point the Go engine at this app's writable, persistent private directory
        // BEFORE any engine call (Init reads media.json + attaches the on-disk
        // stream cache from here). Without it those land outside the sandbox and
        // don't survive a relaunch, so the stream cache neither persists across
        // reboots nor reads back into Settings.
        runCatching { Odmobile.setDataDir(filesDir.absolutePath) }
        // Advertise this client to OpenDeezer Connect peers.
        Engine.setClientInfo("android", "OpenDeezer (Android)")
        // Keep any placed home-screen widget in step with playback. Does
        // nothing (and doesn't create the player) while no widget is placed.
        NowPlayingWidgetProvider.sync(this)
        // Podcast spill files are temporary. The system may empty this directory.
        runCatching { Odmobile.setCacheDir(cacheDir.absolutePath) }
        DownloadNetwork.install(this)
    }

    /**
     * Logs in with the saved login and gets the player ready, for a car that asks
     * for music while no window of the app is open. A window opened later logs in
     * once more; for the same listener the music goes on. Returns the text that
     * says why it did not work, or null.
     */
    suspend fun signIn(): Int? = signingIn.withLock {
        signingOut?.join()
        if (Engine.loggedIn()) return@withLock null
        val arl = withContext(Dispatchers.IO) { Prefs(this@OpenDeezerApplication).loadArl() }
        if (arl.isNullOrBlank()) return@withLock R.string.car_sign_in
        if (!Engine.init(arl)) {
            if (Engine.offlineMode()) applyPlaybackSettings() // for the cached songs, which play without a login
            return@withLock when (Engine.loginErrorKind()) {
                1 -> R.string.car_sign_in
                2 -> R.string.no_internet_title
                else -> R.string.tv_load_error
            }
        }
        val premium = Engine.account()?.premium == true
        // A window can sign out while this logs in.
        if (signingOut?.isCompleted == false || !Engine.loggedIn()) return@withLock R.string.car_sign_in
        player.premium = premium
        player.start()
        applySettings()
        null
    }

    /**
     * Re-apply persisted device + audio settings once logged in. The engine holds
     * these in memory only, so without this they reset on every relaunch. The
     * Connect host also needs the account for same-account auth. Mirrors the iOS
     * RemoteHostStore / AudioPrefs applyOnLaunch().
     */
    fun applySettings() {
        val prefs = Prefs(this)
        if (prefs.connectHostEnabled) Engine.setConnectHostEnabled(true)
        if (prefs.phoneRemoteEnabled) Engine.setWebRemoteEnabled(true)

        applyPlaybackSettings()
        // The stream-cache budget lives in media.json. Init reads it, and
        // SetMediaCacheMB applies a change immediately. Do not copy it through
        // Prefs: that second copy overwrote media.json on every login.
    }

    // The playback settings that need no account: also applied before cached
    // tracks play from the No-Internet screen, so they honour them too.
    fun applyPlaybackSettings() {
        // Login and profile changes can install a new engine client without a route change.
        DownloadNetwork.sync()
        val prefs = Prefs(this)
        if (prefs.replayGain >= 0) Engine.setReplayGain(prefs.replayGain == 1)
        if (prefs.gapless >= 0) Engine.setGapless(prefs.gapless == 1)
        if (prefs.crossfadeMs >= 0) Engine.setCrossfadeMs(prefs.crossfadeMs)
    }
}
