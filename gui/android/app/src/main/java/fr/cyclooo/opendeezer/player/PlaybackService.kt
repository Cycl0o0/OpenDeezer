package fr.cyclooo.opendeezer.player

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.content.pm.ServiceInfo
import android.graphics.Bitmap
import android.graphics.drawable.BitmapDrawable
import android.media.AudioAttributes
import android.media.AudioFocusRequest
import android.media.AudioManager
import android.os.Build
import android.os.Bundle
import android.os.Process
import android.support.v4.media.MediaBrowserCompat.MediaItem
import android.support.v4.media.MediaMetadataCompat
import android.support.v4.media.session.MediaSessionCompat
import android.support.v4.media.session.PlaybackStateCompat
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import androidx.core.content.ContextCompat
import androidx.media.MediaBrowserServiceCompat
import androidx.media.MediaSessionManager
import androidx.media.session.MediaButtonReceiver
import coil.Coil
import coil.request.ImageRequest
import fr.cyclooo.opendeezer.OpenDeezerApplication
import fr.cyclooo.opendeezer.R
import fr.cyclooo.opendeezer.engine.Engine
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.launch
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.coroutines.withContext
import kotlin.coroutines.resume

/**
 * Foreground media-playback service. The Go engine renders audio in-process;
 * this service keeps the process out of the cached-app freezer while the app
 * is backgrounded, publishes a MediaSession (lock-screen / notification /
 * media-button controls) and arbitrates audio focus so playback pauses for
 * phone calls and other media apps.
 *
 * It is also what a car browses ([MediaTree]), with no window of the app open.
 */
class PlaybackService : MediaBrowserServiceCompat() {

    private val app get() = application as OpenDeezerApplication
    private val player get() = app.player
    private val tree by lazy { MediaTree(this, player) }
    // What was chosen in the car and is still being fetched.
    private var opening: Job? = null
    private val isOpening get() = opening?.isActive == true
    private var listener = "" // whose lists the tree shows

    private var session: MediaSessionCompat? = null
    private var scope: CoroutineScope? = null
    private var audioManager: AudioManager? = null
    private var focusRequest: AudioFocusRequest? = null
    private var hasFocus = false
    private var pausedByFocusLoss = false
    private var lastNotifKey = ""

    // Lock-screen / notification artwork. artUrl is the track art currently
    // loaded (or loading); artBitmap is the decoded image once ready. lastState
    // lets a late-arriving bitmap refresh the session/notification.
    private var artUrl: String? = null
    private var artBitmap: Bitmap? = null
    private var lastState: PlayerState = PlayerState()

    private val focusListener = AudioManager.OnAudioFocusChangeListener { change ->
        val c = player
        when (change) {
            AudioManager.AUDIOFOCUS_LOSS -> {
                hasFocus = false
                pausedByFocusLoss = false
                if (c.state.value.isPlaying) c.pause()
            }
            AudioManager.AUDIOFOCUS_LOSS_TRANSIENT -> {
                if (c.state.value.isPlaying) {
                    pausedByFocusLoss = true
                    c.pause()
                    // Release the OS audio device so the call audio path is free.
                    Engine.setOutputSuspended(true)
                }
            }
            AudioManager.AUDIOFOCUS_GAIN -> {
                hasFocus = true
                Engine.setOutputSuspended(false)
                if (pausedByFocusLoss) {
                    pausedByFocusLoss = false
                    c.resume()
                }
            }
            // TRANSIENT_CAN_DUCK: keep playing; on O+ the system ducks for us.
        }
    }

    override fun onCreate() {
        super.onCreate()
        audioManager = getSystemService(Context.AUDIO_SERVICE) as AudioManager
        createChannel()
        session = MediaSessionCompat(this, "OpenDeezer").apply {
            setCallback(object : MediaSessionCompat.Callback() {
                override fun onPlay() {
                    // A car asks for music when it connects: nothing is loaded then.
                    if (bound && player.state.value.current == null) {
                        open(ifNot = R.string.np_nothing_playing) { playAnything() }
                    } else {
                        player.resume()
                    }
                }

                override fun onPlayFromMediaId(mediaId: String, extras: Bundle?) =
                    open(ifNot = R.string.tv_load_error, cached = tree.isCached(mediaId)) { tree.play(mediaId) }

                // By voice. "Play music" comes without words.
                override fun onPlayFromSearch(query: String?, extras: Bundle?) {
                    val asked = Asked.from(query.orEmpty()) { extras?.getString(it) }
                    open(ifNot = R.string.search_no_results) {
                        if (asked.name.isEmpty()) playAnything() else tree.play(asked)
                    }
                }

                override fun onPause() {
                    player.pause()
                }

                override fun onSkipToNext() {
                    player.next()
                }

                override fun onSkipToPrevious() {
                    player.prev()
                }

                override fun onSeekTo(pos: Long) {
                    player.seek(pos)
                }

                override fun onStop() {
                    player.stopPlayback()
                }

                // Lock-screen / Android Auto shuffle + repeat toggles map to the
                // controller (which forwards to the engine / any Connect remote).
                override fun onSetShuffleMode(shuffleMode: Int) {
                    player.setShuffle(shuffleMode != PlaybackStateCompat.SHUFFLE_MODE_NONE)
                }

                override fun onSetRepeatMode(repeatMode: Int) {
                    player.setRepeat(
                        when (repeatMode) {
                            PlaybackStateCompat.REPEAT_MODE_ONE -> 2
                            PlaybackStateCompat.REPEAT_MODE_ALL,
                            PlaybackStateCompat.REPEAT_MODE_GROUP,
                            -> 1
                            else -> 0
                        },
                    )
                }
            })
            isActive = true
        }
        sessionToken = session?.sessionToken
        scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate).also { scope ->
            scope.launch { player.state.collect { onState(it) } }
        }
    }

    // ---- browsing, for a car ----

    override fun onUnbind(intent: Intent?): Boolean {
        bound = false
        return true // or the system does not tell when the next one leaves
    }

    // The tree names the listener's playlists: only for the system, for Android Auto
    // and the assistant, and for apps that may control media anyway.
    // Nobody gets the root of what played last: it would log in at each start of the phone.
    override fun onGetRoot(clientPackageName: String, clientUid: Int, rootHints: Bundle?): BrowserRoot? {
        val trusted = clientUid == Process.myUid() || clientUid == Process.SYSTEM_UID ||
            isKnownCar(clientPackageName) || MediaSessionManager.getSessionManager(this).isTrustedForMediaControl(currentBrowserInfo)
        if (!trusted || rootHints?.getBoolean(BrowserRoot.EXTRA_RECENT) == true) return null
        noteBound(this)
        return BrowserRoot(MediaTree.ROOT, null)
    }

    /** Android Auto or the assistant, by the certificate: they need not have the right to control media. */
    private fun isKnownCar(name: String): Boolean = Build.VERSION.SDK_INT >= 28 && CARS[name].orEmpty().any { certificate ->
        val sha256 = certificate.chunked(2) { it.toString().toInt(16).toByte() }.toByteArray()
        packageManager.hasSigningCertificate(name, sha256, PackageManager.CERT_INPUT_SHA256)
    }

    override fun onLoadChildren(parentId: String, result: Result<MutableList<MediaItem>>) {
        if (parentId == MediaTree.ROOT) return result.sendResult(tree.root().toMutableList())
        result.detach()
        scope?.launch {
            val problem = signIn(cached = tree.isCached(parentId))
            val items = if (problem == null || Engine.offlineMode()) tree.children(parentId) else null
            if (items == null) say(problem ?: R.string.tv_load_error)
            result.sendResult(items?.toMutableList())
        }
    }

    /**
     * Logs in if need be and starts what was chosen in the car. The service goes to
     * the foreground first: the system allows that only right after the choice.
     */
    private fun open(ifNot: Int, cached: Boolean = false, begin: suspend () -> Boolean) {
        opening?.cancel()
        opening = scope?.launch {
            val problem = signIn(cached)
            // Without a network, the songs kept on the phone still play.
            if (problem != null && !Engine.offlineMode() || !begin()) say(problem ?: ifNot)
            else if (problem != null) player.startOffline()
            if (player.state.value.current == null) standDown()
        }
        if (!alive && isOpening) start(this)
    }

    /** What keeps the login from working, or null. Known to be offline, [cached] songs do not wait for it again. */
    private suspend fun signIn(cached: Boolean): Int? {
        if (cached && Engine.offlineMode()) return R.string.no_internet_title
        return app.signIn().also { if (it == null) followListener(quietly = listener.isEmpty()) }
    }

    /** Another listener: the lists of the last one go, on the car's screen too unless [quietly]. */
    private fun followListener(quietly: Boolean, now: String = Engine.libraryListener()) {
        if (now == listener) return
        listener = now
        tree.forget()
        if (quietly) return
        for (list in listOf(MediaTree.LIKED, MediaTree.PLAYLISTS, MediaTree.FLOW, MediaTree.RECENT, MediaTree.CACHED)) {
            notifyChildrenChanged(list)
        }
    }

    private suspend fun playAnything(): Boolean {
        val wanted = player.listenerGuard()
        return resumeSaved() || wanted() && tree.play("${MediaTree.FLOW}/") ||
            wanted() && tree.playAll(MediaTree.CACHED)
    }

    private suspend fun resumeSaved(): Boolean = suspendCancellableCoroutine { done ->
        player.resumeSavedSession(Engine.libraryListener()) { if (done.isActive) done.resume(it) }
    }

    /** Shows [message] on the car's screen, unless something is loaded. */
    private fun say(message: Int) {
        if (player.state.value.current != null) return
        session?.setPlaybackState(
            PlaybackStateCompat.Builder()
                .setActions(ACTIONS)
                .setState(PlaybackStateCompat.STATE_ERROR, 0L, 0f)
                .setErrorMessage(PlaybackStateCompat.ERROR_CODE_APP_ERROR, getString(message))
                .build(),
        )
    }

    /** Nothing is loaded any more. A car that is still bound keeps the service, without its notification. */
    private fun standDown() {
        if (!alive) return
        alive = false
        stopForeground(STOP_FOREGROUND_REMOVE)
        stopSelf()
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        session?.let { MediaButtonReceiver.handleIntent(it, intent) }
        val notif = buildNotification(player.state.value)
        if (Build.VERSION.SDK_INT >= 29) {
            startForeground(NOTIF_ID, notif, ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PLAYBACK)
        } else {
            startForeground(NOTIF_ID, notif)
        }
        if (player.state.value.current == null && !isOpening) {
            // Cold start with no app (e.g. a media-button press after process
            // death restarted us via MediaButtonReceiver): there is nothing to
            // control, so don't stay foreground with a dead placeholder
            // notification the user can't dismiss.
            alive = false
            stopForeground(STOP_FOREGROUND_REMOVE)
            stopSelf(startId)
            return START_NOT_STICKY
        }
        alive = true
        return START_NOT_STICKY
    }

    override fun onTaskRemoved(rootIntent: Intent?) {
        // Swiped from recents: stop playback and tear the service down so no
        // zombie audio outlives the visible app. The controller is owned by the
        // Application (not the Activity), so its stopPlayback() still runs here.
        // A car that plays has a screen of its own: there the music goes on.
        if (!bound) {
            player.stopPlayback()
            stopForeground(STOP_FOREGROUND_REMOVE)
            stopSelf()
        }
        super.onTaskRemoved(rootIntent)
    }

    override fun onDestroy() {
        alive = false
        bound = false
        abandonFocus()
        // Never leave the output suspended once focus handling goes away.
        Engine.setOutputSuspended(false)
        scope?.cancel()
        scope = null
        session?.release()
        session = null
        stopForeground(STOP_FOREGROUND_REMOVE)
        super.onDestroy()
    }

    private fun onState(st: PlayerState) {
        if (!st.needsService && !isOpening) standDown()
        followListener(quietly = false, st.listener)
        if (st.current?.id != lastState.current?.id) notifyChildrenChanged(MediaTree.RECENT)
        // Focus is only relevant while this device renders audio locally.
        if (st.isPlaying && st.connectedDevice.isBlank() && !hasFocus) requestFocus()
        lastState = st
        ensureArtwork(st.current?.artworkUrl)
        applyToSession(st)
    }

    /** Publishes [st] to the MediaSession + notification (called on state change and once artwork loads). */
    private fun applyToSession(st: PlayerState) {
        val s = session ?: return
        val t = st.current
        val art = currentArt(t?.artworkUrl)
        val meta = MediaMetadataCompat.Builder()
            .putString(MediaMetadataCompat.METADATA_KEY_TITLE, t?.name ?: getString(R.string.app_name))
            .putString(MediaMetadataCompat.METADATA_KEY_ARTIST, t?.artistLine.orEmpty())
            .putString(MediaMetadataCompat.METADATA_KEY_ALBUM, t?.albumName.orEmpty())
            .putLong(MediaMetadataCompat.METADATA_KEY_DURATION, st.durationMs)
        // Lock-screen artwork: both keys so different OEM lock screens pick it up.
        art?.let {
            meta.putBitmap(MediaMetadataCompat.METADATA_KEY_ALBUM_ART, it)
            meta.putBitmap(MediaMetadataCompat.METADATA_KEY_ART, it)
        }
        s.setMetadata(meta.build())

        // Reflect shuffle/repeat so lock-screen / Auto toggles show the right state.
        s.setShuffleMode(
            if (st.shuffle) PlaybackStateCompat.SHUFFLE_MODE_ALL else PlaybackStateCompat.SHUFFLE_MODE_NONE,
        )
        s.setRepeatMode(
            when (st.repeatMode) {
                2 -> PlaybackStateCompat.REPEAT_MODE_ONE
                1 -> PlaybackStateCompat.REPEAT_MODE_ALL
                else -> PlaybackStateCompat.REPEAT_MODE_NONE
            },
        )

        val playbackState = when (st.state) {
            Engine.PLAYING -> PlaybackStateCompat.STATE_PLAYING
            Engine.PAUSED -> PlaybackStateCompat.STATE_PAUSED
            Engine.LOADING -> PlaybackStateCompat.STATE_BUFFERING
            else -> PlaybackStateCompat.STATE_STOPPED
        }
        s.setPlaybackState(
            PlaybackStateCompat.Builder()
                .setActions(ACTIONS)
                .setState(playbackState, st.positionMs, if (st.hasEpisodeSpeed) st.episodeSpeed.toFloat() else 1f)
                .build(),
        )

        // Re-notify on track/state/artwork changes; position rides the session state.
        val key = "${t?.id}|${st.state}|${st.durationMs}|${art != null}"
        if (alive && key != lastNotifKey) {
            lastNotifKey = key
            runCatching { NotificationManagerCompat.from(this).notify(NOTIF_ID, buildNotification(st)) }
        }
    }

    /** The decoded artwork bitmap iff it belongs to [url] (guards fast track skips). */
    private fun currentArt(url: String?): Bitmap? =
        if (!url.isNullOrBlank() && url == artUrl) artBitmap else null

    /**
     * Loads the track artwork (via Coil, off the main thread) for the lock-screen
     * / notification image, then refreshes the session once it's ready. Best-effort
     * — a failed/absent load just leaves the small icon. Skips work when the art
     * URL hasn't changed.
     */
    private fun ensureArtwork(url: String?) {
        if (url.isNullOrBlank()) {
            artUrl = null
            artBitmap = null
            return
        }
        if (url == artUrl) return // already loaded / loading for this track
        artUrl = url
        artBitmap = null
        scope?.launch {
            val bmp = withContext(Dispatchers.IO) {
                runCatching {
                    val req = ImageRequest.Builder(applicationContext)
                        .data(url)
                        .allowHardware(false) // MediaSession/notification need a software bitmap
                        .build()
                    (Coil.imageLoader(applicationContext).execute(req).drawable as? BitmapDrawable)?.bitmap
                }.getOrNull()
            }
            // Apply only if this is still the current track's art (a fast skip
            // may have superseded it).
            if (artUrl == url && bmp != null) {
                artBitmap = bmp
                applyToSession(lastState)
            }
        }
    }

    private fun requestFocus() {
        val am = audioManager ?: return
        val granted = if (Build.VERSION.SDK_INT >= 26) {
            val req = focusRequest ?: AudioFocusRequest.Builder(AudioManager.AUDIOFOCUS_GAIN)
                .setAudioAttributes(
                    AudioAttributes.Builder()
                        .setUsage(AudioAttributes.USAGE_MEDIA)
                        .setContentType(AudioAttributes.CONTENT_TYPE_MUSIC)
                        .build(),
                )
                .setOnAudioFocusChangeListener(focusListener)
                .build()
                .also { focusRequest = it }
            am.requestAudioFocus(req)
        } else {
            @Suppress("DEPRECATION")
            am.requestAudioFocus(focusListener, AudioManager.STREAM_MUSIC, AudioManager.AUDIOFOCUS_GAIN)
        }
        hasFocus = granted == AudioManager.AUDIOFOCUS_REQUEST_GRANTED
        if (hasFocus) {
            // A synchronous grant after a transient loss (call ends, another app
            // releases focus) may not deliver an async AUDIOFOCUS_GAIN, so the
            // output could stay suspended → silent playback. Un-suspend here and
            // clear any pending focus-loss resume so audio actually resumes.
            pausedByFocusLoss = false
            Engine.setOutputSuspended(false)
        }
    }

    private fun abandonFocus() {
        val am = audioManager ?: return
        if (Build.VERSION.SDK_INT >= 26) {
            focusRequest?.let { am.abandonAudioFocusRequest(it) }
        } else {
            @Suppress("DEPRECATION")
            am.abandonAudioFocus(focusListener)
        }
        hasFocus = false
    }

    private fun createChannel() {
        if (Build.VERSION.SDK_INT < 26) return
        val nm = getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
        nm.createNotificationChannel(
            NotificationChannel(CHANNEL_ID, getString(R.string.notif_channel_playback), NotificationManager.IMPORTANCE_LOW),
        )
    }

    private fun buildNotification(st: PlayerState): Notification {
        val t = st.current
        val contentIntent = (packageManager.getLaunchIntentForPackage(packageName)
            ?: packageManager.getLeanbackLaunchIntentForPackage(packageName))?.let {
            PendingIntent.getActivity(this, 0, it, PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE)
        }
        return NotificationCompat.Builder(this, CHANNEL_ID)
            .setSmallIcon(R.drawable.ic_launcher_foreground)
            .setLargeIcon(currentArt(t?.artworkUrl))
            .setContentTitle(t?.name ?: getString(R.string.app_name))
            .setContentText(t?.artistLine.orEmpty())
            .setContentIntent(contentIntent)
            .setOnlyAlertOnce(true)
            .setVisibility(NotificationCompat.VISIBILITY_PUBLIC)
            .addAction(
                NotificationCompat.Action(
                    android.R.drawable.ic_media_previous, getString(R.string.action_previous),
                    MediaButtonReceiver.buildMediaButtonPendingIntent(this, PlaybackStateCompat.ACTION_SKIP_TO_PREVIOUS),
                ),
            )
            .addAction(
                if (st.isPlaying) {
                    NotificationCompat.Action(
                        android.R.drawable.ic_media_pause, getString(R.string.action_pause),
                        MediaButtonReceiver.buildMediaButtonPendingIntent(this, PlaybackStateCompat.ACTION_PAUSE),
                    )
                } else {
                    NotificationCompat.Action(
                        android.R.drawable.ic_media_play, getString(R.string.action_play),
                        MediaButtonReceiver.buildMediaButtonPendingIntent(this, PlaybackStateCompat.ACTION_PLAY),
                    )
                },
            )
            .addAction(
                NotificationCompat.Action(
                    android.R.drawable.ic_media_next, getString(R.string.action_next),
                    MediaButtonReceiver.buildMediaButtonPendingIntent(this, PlaybackStateCompat.ACTION_SKIP_TO_NEXT),
                ),
            )
            .setStyle(
                androidx.media.app.NotificationCompat.MediaStyle()
                    .setMediaSession(session?.sessionToken)
                    .setShowActionsInCompactView(0, 1, 2),
            )
            .build()
    }

    companion object {
        /** True after onStartCommand has kept the service. Cleared once nothing is loaded. */
        @Volatile var alive: Boolean = false
            private set

        /** The activity is started. A rejected start is retried only on the next entry. */
        @Volatile var activityStarted: Boolean = false
            private set

        /** A car, or another app that may browse, is connected. */
        @Volatile private var bound: Boolean = false

        @Volatile private var wanted: Boolean = false
        @Volatile private var triedThisForeground: Boolean = false

        private const val CHANNEL_ID = "playback"
        private const val NOTIF_ID = 1

        // The release certificates (SHA-256) that Google's sample for media apps lists.
        private val CARS = mapOf(
            "com.google.android.projection.gearhead" to listOf(
                "fdb00c43dbde8b51cb312aa81d3b5fa17713adb94b28f598d77f8eb89daceedf",
                "1ca8dcc0bed3cbd872d2cb791200c0292ca9975768a82d676b8b424fb65b5295",
            ),
            "com.google.android.googlequicksearchbox" to listOf(
                "f0fd6c5b410f25cb25c3b53346c8972fae30f8ee7411df910480ad6b2d60db83",
            ),
        )

        private const val ACTIONS =
            PlaybackStateCompat.ACTION_PLAY or PlaybackStateCompat.ACTION_PAUSE or
                PlaybackStateCompat.ACTION_PLAY_PAUSE or PlaybackStateCompat.ACTION_STOP or
                PlaybackStateCompat.ACTION_SKIP_TO_NEXT or PlaybackStateCompat.ACTION_SKIP_TO_PREVIOUS or
                PlaybackStateCompat.ACTION_SEEK_TO or PlaybackStateCompat.ACTION_PLAY_FROM_MEDIA_ID or
                PlaybackStateCompat.ACTION_PLAY_FROM_SEARCH or
                PlaybackStateCompat.ACTION_SET_SHUFFLE_MODE or PlaybackStateCompat.ACTION_SET_REPEAT_MODE

        /** False when the system rejects the start. Does not mean the service is up. */
        fun start(context: Context): Boolean =
            runCatching {
                ContextCompat.startForegroundService(context, Intent(context, PlaybackService::class.java))
                true
            }.getOrDefault(false)

        fun noteActivityStarted(context: Context) {
            activityStarted = true
            triedThisForeground = false
            considerStart(context)
        }

        fun noteActivityStopped() {
            activityStarted = false
        }

        private fun noteBound(context: Context) {
            bound = true
            triedThisForeground = false
            considerStart(context)
        }

        /**
         * Ask for the service. A failed start is not remembered as running. When it is no
         * longer wanted it goes by itself ([standDown]): only it knows whether a car is
         * still waiting for something.
         */
        fun noteWanted(context: Context, want: Boolean) {
            wanted = want
            if (!want) triedThisForeground = false
            considerStart(context)
        }

        private fun considerStart(context: Context) {
            if (!wanted || alive || !(activityStarted || bound) || triedThisForeground) return
            triedThisForeground = true
            start(context)
        }
    }
}
