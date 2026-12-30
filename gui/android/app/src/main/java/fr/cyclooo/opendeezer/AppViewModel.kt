package fr.cyclooo.opendeezer

import android.app.Application
import android.webkit.CookieManager
import android.webkit.WebStorage
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import fr.cyclooo.opendeezer.data.Prefs
import fr.cyclooo.opendeezer.engine.Account
import fr.cyclooo.opendeezer.engine.Engine
import fr.cyclooo.opendeezer.engine.ShelfSource
import fr.cyclooo.opendeezer.engine.Track
import fr.cyclooo.opendeezer.engine.UpdateInfo
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withContext
import kotlin.coroutines.resume

enum class AuthStage { LOADING, NEEDS_LOGIN, NO_INTERNET, READY }

class AppViewModel(app: Application) : AndroidViewModel(app) {

    private val prefs = Prefs(app)

    // The controller is owned by the Application (an app-lifetime scope), not the
    // Activity's viewModelScope: playback + its poll loop must outlive Activity/
    // ViewModel teardown (swipe-from-recents) so the foreground service can never
    // strand zombie audio nothing drives. See OpenDeezerApplication.
    private val owner = app as OpenDeezerApplication
    val player = owner.player

    var stage by mutableStateOf(AuthStage.LOADING)
        private set
    var account by mutableStateOf<Account?>(null)
        private set
    var loginError by mutableStateOf<String?>(null)
        private set
    var busy by mutableStateOf(false)
        private set
    var updateInfo by mutableStateOf<UpdateInfo?>(null)
        private set

    private val fileJobs = owner.fileDownloads
    internal val exports get() = fileJobs.current

    // Counts the logins, the sign-outs and the Family attempts. Only the last of them
    // may set stage, busy and account. It also changes on a failed attempt, which keeps
    // the same profile and library: a Settings approval from before it still expires.
    var listenerEpoch by mutableStateOf(0)
        private set

    var profileGeneration by mutableStateOf(0)
        private set
    // The Family profile that is active but could not be saved for the next launch.
    var unsavedProfileId by mutableStateOf<String?>(null)
        private set

    internal var shelfOpen by mutableStateOf(false)
        private set
    private var shelfRequest: ShelfSource? = null

    internal fun openShelf(source: ShelfSource?) {
        if (shelfOpen || busy || savedListener.isBlank()) return
        shelfRequest = source
        shelfOpen = true
    }

    internal fun takeShelfRequest() = shelfRequest.also { shelfRequest = null }

    internal fun closeShelf() {
        shelfOpen = false
        shelfRequest = null
    }

    var savedListener by mutableStateOf("")
        private set

    // Cached tracks the No-Internet screen can play. Empty unless the engine
    // came up in offline mode with something in its cache.
    var offlineTracks by mutableStateOf<List<Track>>(emptyList())
        private set

    // The last ARL that failed Engine.init — the WebView auto-capture must not
    // retry it in a loop (the login page would reset every few seconds).
    private var lastFailedArl: String? = null

    // A login that found no internet, and is not saved: Retry takes it.
    private var unsavedArl: String? = null

    init {
        viewModelScope.launch {
            val saved = withContext(Dispatchers.IO) { prefs.loadArl() }
            if (saved.isNullOrBlank()) {
                stage = AuthStage.NEEDS_LOGIN
            } else {
                login(saved, persist = false)
            }
        }
        // F-Droid builds disable every upstream update path and rely on the
        // repository client. GitHub builds keep one non-blocking launch check.
        if (BuildConfig.ENABLE_UPSTREAM_UPDATES) checkForUpdate()
    }

    /** Silently checks GitHub for a newer release; surfaces it via [updateInfo] if found. */
    fun checkForUpdate() {
        viewModelScope.launch {
            val info = Engine.checkUpdate()
            if (info?.hasUpdate == true) updateInfo = info
        }
    }

    fun dismissUpdate() {
        updateInfo = null
    }

    /** [auto] marks a WebView-captured ARL: a token that already failed is ignored. */
    fun login(arl: String, persist: Boolean = true, auto: Boolean = false) {
        if (auto && arl == lastFailedArl) return
        if (arl.isBlank()) {
            loginError = getApplication<Application>().getString(R.string.login_error_empty_arl)
            stage = AuthStage.NEEDS_LOGIN
            return
        }
        loginError = null
        unsavedArl = null
        unsavedProfileId = null
        fileJobs.bind("")
        val epoch = ++listenerEpoch
        DownloadNetwork.dismiss()
        closeShelf()
        busy = true
        stage = AuthStage.LOADING
        Engine.shows("")
        viewModelScope.launch {
            owner.signingOut?.join()
            if (epoch != listenerEpoch) return@launch
            val ok = Engine.init(arl)
            if (epoch != listenerEpoch) return@launch
            if (!ok) {
                val failureKind = Engine.loginErrorKind()
                // Tell "offline" apart from "bad/expired ARL": when the engine
                // reports no internet (kind 2), keep the saved credentials and
                // show the No-Internet screen (with Retry) instead of wiping
                // prefs and bouncing the user back to sign-in.
                if (failureKind == 2) {
                    savedListener = Engine.savedListener()
                    offlineTracks = if (Engine.offlineMode()) {
                        Engine.cacheInfo().tracks.map { it.asTrack() }
                    } else {
                        emptyList()
                    }
                    if (offlineTracks.isNotEmpty() || savedListener.isNotEmpty()) owner.applyPlaybackSettings()
                    busy = false
                    if (persist) unsavedArl = arl
                    stage = AuthStage.NO_INTERNET
                    return@launch
                }
                lastFailedArl = arl
                loginError = getApplication<Application>().getString(R.string.login_error_failed)
                // Kind 1 is the engine's definitive expired/invalid signal.
                // persist=false is used only for the saved-token launch/retry
                // path: clear that rejected saved value, but never let a bad
                // manually entered token erase a different retained credential.
                if (failureKind == 1 && !persist && !clearStoredArl()) {
                    loginError = getApplication<Application>().getString(R.string.login_error_secure_clear)
                }
                clearWebLoginData()
                busy = false
                stage = AuthStage.NEEDS_LOGIN
                return@launch
            }
            val acct = Engine.account()
            if (epoch != listenerEpoch) return@launch
            if (acct == null || !acct.loggedIn) {
                // Engine.init succeeded, so explicitly drop its in-memory client
                // before returning to sign-in even though the saved credential is
                // retained for a later retry.
                Engine.logout()
                account = null
                lastFailedArl = arl
                loginError = getApplication<Application>().getString(R.string.login_error_account)
                // Engine.init succeeded, so account parsing failure is not proof
                // that the stored credential is invalid. Preserve it for retry.
                clearWebLoginData()
                busy = false
                stage = AuthStage.NEEDS_LOGIN
                return@launch
            }
            if (persist && !withContext(Dispatchers.IO) { prefs.saveArl(arl) }) {
                Engine.logout()
                account = null
                lastFailedArl = null
                loginError = getApplication<Application>().getString(R.string.login_error_secure_storage)
                clearWebLoginData()
                busy = false
                stage = AuthStage.NEEDS_LOGIN
                return@launch
            }
            account = acct
            lastFailedArl = null
            clearWebLoginData()
            busy = false
            // Free and premium accounts both reach the app — a Free account
            // streams full tracks at 128 kbps (not 30s previews). Only the
            // per-track Download action is premium-only, so record premium
            // before READY so every screen's TrackRow reads a stable value.
            player.premium = acct.premium
            savedListener = Engine.savedListener()
            offlineTracks = emptyList()
            player.refreshOfflineIds()
            fileJobs.bind(Engine.libraryListener())
            Engine.shows(Engine.libraryListener())
            stage = AuthStage.READY
            player.start()
            owner.applySettings()
        }
    }

    /**
     * Re-attempts sign-in with the new ARL, or else the saved one. Backs the
     * No-Internet screen's Retry button — reuses the exact launch path, so a
     * recovered connection proceeds to READY, a still-offline engine stays on
     * NO_INTERNET, and an expired ARL falls through to NEEDS_LOGIN.
     */
    fun retry() {
        unsavedArl?.let { return login(it) }
        fileJobs.bind("")
        listenerEpoch++
        DownloadNetwork.dismiss()
        closeShelf()
        busy = true
        stage = AuthStage.LOADING
        Engine.shows("")
        viewModelScope.launch {
            val saved = withContext(Dispatchers.IO) { prefs.loadArl() }
            if (saved.isNullOrBlank()) {
                busy = false
                stage = AuthStage.NEEDS_LOGIN
            } else {
                login(saved, persist = false)
            }
        }
    }

    // The shelf can change while a cache read is on a worker. Keep the
    // flat cold-start list in sync on return from removal or a partial save.
    internal fun updateSavedTracks(owner: String) {
        if (stage != AuthStage.NO_INTERNET || busy || savedListener != owner) return
        // A confirmed removal can outlive the dialog that initiated it.
        viewModelScope.launch {
            val rows = Engine.cacheInfo(owner).tracks.map { it.asTrack() }
            if (stage == AuthStage.NO_INTERNET && !busy && savedListener == owner) offlineTracks = rows
        }
    }

    internal fun playSaved(owner: String, songs: List<Track>, index: Int): Boolean {
        if (busy || owner.isBlank() || owner != savedListener || owner != Engine.savedListener() ||
            stage != AuthStage.READY && stage != AuthStage.NO_INTERNET || index !in songs.indices
        ) return false
        player.playQueue(songs, index)
        if (stage == AuthStage.NO_INTERNET) player.startOffline()
        return true
    }

    /**
     * Plays the cached tracks from [index], continuing down the list. Backs the
     * No-Internet screen: nobody is logged in, so only the player's poll loop
     * is started; the queue, media session and notification work as usual.
     */
    fun playOffline(index: Int) {
        val tracks = offlineTracks
        if (tracks.isEmpty()) return
        // Queue first: the poll's first tick then finds it in place instead of
        // mirroring an empty queue to the engine alongside this one.
        player.playQueue(tracks, index)
        player.startOffline()
    }

    // Switches Family profile. The engine saves the outgoing session and
    // empties playback; the UI then drops that listener's queue and library.
    // 0 is a failure: the listener stays and the music goes on. 2 has switched, but
    // the next launch would start with the last profile: a warning offers Retry.
    fun switchProfile(userId: String) {
        if (userId.isBlank() || busy) return
        if (userId == account?.userId) return
        fileJobs.bind("")
        val epoch = ++listenerEpoch
        DownloadNetwork.dismiss()
        closeShelf()
        busy = true
        viewModelScope.launch {
            try {
                val result = Engine.switchProfile(userId)
                if (epoch != listenerEpoch) return@launch
                savedListener = Engine.savedListener()
                fileJobs.bind(Engine.libraryListener())
                if (result == 0) {
                    android.widget.Toast.makeText(
                        getApplication<Application>(),
                        R.string.profile_switch_failed,
                        android.widget.Toast.LENGTH_SHORT
                    ).show()
                    return@launch
                }
                player.resetForProfileSwitch()
                val now = Engine.account()
                if (epoch != listenerEpoch) return@launch
                if (now != null) {
                    account = now
                    player.premium = now.premium
                }
                unsavedProfileId = if (result == 2) userId else null
                profileGeneration++
                Engine.shows(Engine.libraryListener())
            } finally {
                if (epoch == listenerEpoch) busy = false
                if (!isActive) Engine.shows("") // the app was closed: nothing follows the engine any more
            }
        }
    }

    // Only saves the profile that is active: the engine refuses once it is another one.
    fun retrySaveProfile() {
        val id = unsavedProfileId ?: return
        if (busy) return
        val epoch = listenerEpoch
        val listener = Engine.libraryListener()
        unsavedProfileId = null
        busy = true
        viewModelScope.launch {
            try {
                val saved = Engine.saveProfile(listener)
                if (epoch == listenerEpoch && !saved) unsavedProfileId = id
            } finally {
                if (epoch == listenerEpoch) busy = false
            }
        }
    }

    fun dismissUnsavedProfileWarning() {
        unsavedProfileId = null
    }

    fun logout() {
        if (owner.signingOut?.isCompleted == false) return
        val epoch = ++listenerEpoch
        unsavedArl = null
        unsavedProfileId = null
        fileJobs.bind("")
        savedListener = ""
        offlineTracks = emptyList()
        // Only the app's own side stops here. A stop or an empty queue sent ahead of
        // Engine.logout() would replace the resume point that Go saves there.
        player.suspendForLogout()
        // Stop serving/advertising for the signed-out account: the Connect host
        // and web remote would otherwise keep accepting commands with its ARL.
        Engine.setConnectHostEnabled(false)
        Engine.setWebRemoteEnabled(false)
        DownloadNetwork.dismiss()
        closeShelf()
        busy = true
        stage = AuthStage.LOADING
        Engine.shows("")
        account = null
        owner.signingOut = viewModelScope.launch {
            var credentialCleared = false
            try {
                // Logout is a security boundary: cancellation or a storage
                // failure must not skip the remaining cleanup steps.
                withContext(NonCancellable) {
                    // Keep durable credential deletion off Compose's main thread.
                    credentialCleared = clearStoredArl()
                    // Go saves the resume point, cancels in-flight downloads,
                    // halts any Connect peer, stops playback and wipes the
                    // session in one ordered call.
                    Engine.logout()
                    player.endSuspension()
                    // CookieManager clears asynchronously. Await its callback
                    // before exposing the WebView or it can re-capture the
                    // signed-out ARL.
                    clearWebLoginData()
                }
            } finally {
                // Never strand the UI even if an unexpected cleanup error escapes.
                if (epoch == listenerEpoch) {
                    loginError = if (credentialCleared) {
                        null
                    } else {
                        getApplication<Application>().getString(R.string.login_error_secure_clear)
                    }
                    busy = false
                    stage = AuthStage.NEEDS_LOGIN
                }
            }
        }
    }

    /** Removes both current and legacy persisted credentials off the main thread. */
    private suspend fun clearStoredArl(): Boolean = withContext(Dispatchers.IO) {
        prefs.clear()
    }

    private suspend fun clearWebLoginData() {
        // A non-null CookieManager callback is delivered through the calling
        // thread's Looper. Pin the bridge to Main so future call-site changes
        // cannot accidentally suspend forever on a dispatcher without one.
        withContext(Dispatchers.Main.immediate) {
            val cookies = runCatching { CookieManager.getInstance() }.getOrNull()
            if (cookies != null) {
                suspendCancellableCoroutine { continuation ->
                    runCatching {
                        cookies.removeAllCookies {
                            runCatching { cookies.flush() }
                            if (continuation.isActive) continuation.resume(Unit)
                        }
                    }.onFailure {
                        if (continuation.isActive) continuation.resume(Unit)
                    }
                }
            }
            runCatching { WebStorage.getInstance().deleteAllData() }
        }
    }
}
