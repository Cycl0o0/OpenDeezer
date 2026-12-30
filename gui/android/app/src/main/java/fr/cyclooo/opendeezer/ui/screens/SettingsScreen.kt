package fr.cyclooo.opendeezer.ui.screens

import androidx.compose.runtime.collectAsState
import fr.cyclooo.opendeezer.DownloadNetwork
import android.content.ComponentName
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.BitmapFactory
import android.net.Uri
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import fr.cyclooo.opendeezer.LastFMLogin
import fr.cyclooo.opendeezer.LastFMDialog
import fr.cyclooo.opendeezer.AIContentSetting
import fr.cyclooo.opendeezer.RecommendationButton
import fr.cyclooo.opendeezer.LocalShelf
import androidx.compose.foundation.Image
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.Remove
import androidx.compose.material.icons.filled.RestartAlt
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Slider
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import fr.cyclooo.opendeezer.BuildConfig
import fr.cyclooo.opendeezer.R
import fr.cyclooo.opendeezer.data.Prefs
import fr.cyclooo.opendeezer.engine.Account
import fr.cyclooo.opendeezer.engine.CacheInfo
import fr.cyclooo.opendeezer.engine.ConnectHostInfo
import fr.cyclooo.opendeezer.engine.cacheMegabytes
import fr.cyclooo.opendeezer.engine.Engine
import fr.cyclooo.opendeezer.engine.Listener
import fr.cyclooo.opendeezer.engine.UpdateInfo
import fr.cyclooo.opendeezer.engine.WebRemoteInfo
import fr.cyclooo.opendeezer.player.DownloadStore
import fr.cyclooo.opendeezer.player.PlayerController
import fr.cyclooo.opendeezer.ui.theme.LocalMaterialYou
import fr.cyclooo.opendeezer.ui.theme.materialYouSupported
import kotlin.math.roundToInt
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

// Stream-cache stepper bounds (MB): step in 128 MB increments up to 4 GB.
private const val MEDIA_CACHE_STEP = 128
private const val MEDIA_CACHE_MAX = 4096

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun SettingsScreen(
    lastFM: LastFMLogin,
    filter: AIContentSetting,
    account: Account?,
    player: PlayerController,
    onBack: () -> Unit,
    onEqualizer: () -> Unit,
    onLogout: () -> Unit,
    onSwitchProfile: (String) -> Unit,
) {
    val data by DownloadNetwork.settings.collectAsState()
    var replayGain by remember { mutableStateOf(Engine.replayGain()) }
    var gapless by remember { mutableStateOf(Engine.gapless()) }
    var crossfadeSec by remember { mutableFloatStateOf((Engine.crossfadeMs() / 1000f)) }
    var mediaCacheMb by remember { mutableIntStateOf(Engine.mediaCacheMB()) }
    var sleepSelection by remember {
        mutableIntStateOf(
            when {
                Engine.sleepEndOfTrack() -> 5
                Engine.sleepActive() -> when ((Engine.sleepRemainingMs() / 60_000L).toInt()) {
                    in 0 until 15 -> 1
                    in 15 until 30 -> 2
                    in 30 until 45 -> 3
                    else -> 4
                }
                else -> 0
            },
        )
    }
    var webRemoteEnabled by remember { mutableStateOf(Engine.webRemoteInfo()?.enabled ?: false) }
    var remoteInfo by remember { mutableStateOf<WebRemoteInfo?>(null) }
    var remoteQR by remember { mutableStateOf<ByteArray?>(null) }
    var connectHostEnabled by remember { mutableStateOf(Engine.connectHostInfo()?.enabled ?: false) }
    var connectHostInfo by remember { mutableStateOf<ConnectHostInfo?>(null) }
    // Engine-side setting (saved there, not in Prefs); read when the screen opens.
    var requirePairing by remember { mutableStateOf(false) }
    LaunchedEffect(Unit) { requirePairing = Engine.requirePairing() }
    var checkingUpdate by remember { mutableStateOf(false) }
    var updateResult by remember { mutableStateOf<UpdateCheckResult?>(null) }
    val scope = rememberCoroutineScope()
    val context = LocalContext.current
    val prefs = remember(context) { Prefs(context) }

    // Free-only ad-reporting toggle. Seeded from the engine; only loaded/shown for
    // free accounts (premium has no ads). See the disclaimer rendered under it.
    var adsDisabled by remember { mutableStateOf(false) }
    LaunchedEffect(account?.premium) {
        if (account?.premium == false) adsDisabled = Engine.adsDisabled()
    }

    // Download folder: the folder picked with the system picker (a SAF tree
    // Uri), or "" for the default (Music/OpenDeezer). Downloads are written by
    // the engine to private staging and then moved there by DownloadStore, so the
    // engine's own folder setting is not involved.
    var downloadFolder by remember { mutableStateOf(prefs.downloadFolder.orEmpty()) }
    val defaultFolder = remember(context) { DownloadStore(context).defaultLabel() }
    // Storage Access Framework tree picker: the correct way to reach user-visible
    // storage under scoped storage. The grant is persisted so downloads can keep
    // writing there after a relaunch.
    val folderPicker = rememberLauncherForActivityResult(
        ActivityResultContracts.OpenDocumentTree(),
    ) { uri ->
        if (uri != null) {
            val granted = runCatching {
                context.contentResolver.takePersistableUriPermission(
                    uri,
                    Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_GRANT_WRITE_URI_PERMISSION,
                )
            }.isSuccess
            if (granted) {
                // Android caps how many folder grants an app may keep: release
                // the previous folder's grant when switching to another one.
                val previous = prefs.downloadFolder
                if (previous != null && previous != uri.toString()) {
                    runCatching {
                        context.contentResolver.releasePersistableUriPermission(
                            Uri.parse(previous),
                            Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_GRANT_WRITE_URI_PERMISSION,
                        )
                    }
                }
                prefs.downloadFolder = uri.toString()
                downloadFolder = uri.toString()
            }
        }
    }

    LaunchedEffect(connectHostEnabled) {
        connectHostInfo = if (connectHostEnabled) Engine.connectHostInfo() else null
    }

    LaunchedEffect(webRemoteEnabled) {
        if (webRemoteEnabled) {
            remoteInfo = Engine.webRemoteInfo()
            remoteQR = Engine.webRemoteQRPng()
        } else {
            remoteInfo = null
            remoteQR = null
        }
    }

    val qualityLabels = listOf(stringResource(R.string.quality_normal), stringResource(R.string.quality_high), "HiFi")
    val sleepLabels = listOf(stringResource(R.string.common_off), "15", "30", "45", "60", stringResource(R.string.sleep_end))

    var profiles by remember { mutableStateOf<List<Listener>>(emptyList()) }
    val cacheOwner = LocalShelf.current?.listener.orEmpty()
    var cache by remember(cacheOwner) { mutableStateOf(CacheInfo.EMPTY) }
    var confirmClearCache by remember { mutableStateOf(false) }
    // Shrinking the budget evicts files, so the save runs off the UI thread.
    // The shown value changes only after the engine accepts it.
    fun applyMediaCache(mb: Int) {
        scope.launch {
            val ok = withContext(Dispatchers.IO) { Engine.setMediaCacheMB(mb) }
            if (!ok) return@launch
            mediaCacheMb = mb
            cache = Engine.cacheInfo(cacheOwner)
            player.refreshOfflineIds()
        }
    }
    LaunchedEffect(Unit) {
        profiles = Engine.profiles()
    }
    LaunchedEffect(cacheOwner) {
        if (cacheOwner.isNotEmpty()) cache = Engine.cacheInfo(cacheOwner)
    }

    Scaffold(
        topBar = {
            TopAppBar(
                title = { Text(stringResource(R.string.settings_title)) },
                navigationIcon = {
                    IconButton(onClick = onBack) {
                        Icon(Icons.AutoMirrored.Filled.ArrowBack, contentDescription = stringResource(R.string.action_back))
                    }
                },
            )
        },
    ) { padding ->
        Column(
            Modifier.fillMaxSize().padding(padding).verticalScroll(rememberScrollState()).padding(16.dp),
            verticalArrangement = Arrangement.spacedBy(20.dp),
        ) {
            Text(stringResource(R.string.settings_audio_quality), style = MaterialTheme.typography.titleMedium)
            Text(stringResource(R.string.data_wifi_quality), style = MaterialTheme.typography.labelLarge)
            SingleChoiceSegmentedButtonRow(Modifier.fillMaxWidth()) {
                qualityLabels.forEachIndexed { index, label ->
                    SegmentedButton(
                        selected = data.wifi == index,
                        onClick = { DownloadNetwork.update(wifi = index) },
                        shape = SegmentedButtonDefaults.itemShape(index, qualityLabels.size),
                        enabled = canSelectQuality(account, index),
                    ) { Text(label) }
                }
            }
            Text(qualityDescription(data.wifi), style = MaterialTheme.typography.bodySmall)
            Text(stringResource(R.string.data_mobile_quality), style = MaterialTheme.typography.labelLarge)
            SingleChoiceSegmentedButtonRow(Modifier.fillMaxWidth()) {
                qualityLabels.forEachIndexed { index, label ->
                    SegmentedButton(
                        selected = data.mobile == index,
                        onClick = { DownloadNetwork.update(mobile = index) },
                        shape = SegmentedButtonDefaults.itemShape(index, qualityLabels.size),
                        enabled = canSelectQuality(account, index),
                    ) { Text(label) }
                }
            }
            Text(qualityDescription(data.mobile), style = MaterialTheme.typography.bodySmall)
            Text(
                stringResource(R.string.data_next),
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            SettingSwitch(
                stringResource(R.string.data_wifi_only),
                stringResource(R.string.data_wifi_hint),
                data.wifiOnly,
            ) { DownloadNetwork.update(wifiOnly = it) }

            HorizontalDivider()

            FilterSetting(filter)
            RecommendationButton(tv = false)
            Text(stringResource(R.string.share_privacy), style = MaterialTheme.typography.titleMedium)
            var privateMode by remember(lastFM) { mutableStateOf(Engine.listening(0) == 1) }
            var token by remember(lastFM) { mutableStateOf("") }
            var failed by remember(lastFM) { mutableStateOf(false) }
            var brainz by remember(lastFM) { mutableIntStateOf(Engine.listening(2)) }
            SettingSwitch(stringResource(R.string.share_private), stringResource(R.string.share_private_hint), privateMode) {
                lastFM.close()
                failed = !Engine.setListening(0, it)
                privateMode = Engine.listening(0) == 1
                token = ""
            }
            if (!privateMode) {
                if (lastFM.setting >= 0) {
                    SettingSwitch("Last.fm", stringResource(R.string.share_scrobbles), lastFM.setting == 1) {
                        failed = !lastFM.toggle(it)
                    }
                }
                if (brainz >= 0) {
                    SettingSwitch("ListenBrainz", stringResource(R.string.share_scrobbles), brainz == 1) {
                        failed = !Engine.setListening(2, it)
                        brainz = Engine.listening(2)
                    }
                } else {
                    OutlinedTextField(
                        value = token, onValueChange = { token = it },
                        label = { Text(stringResource(R.string.share_brainz_token)) },
                        visualTransformation = PasswordVisualTransformation(), singleLine = true,
                    )
                    OutlinedButton(enabled = token.isNotBlank(), onClick = {
                        failed = !Engine.connectListenBrainz(token)
                        token = ""
                        brainz = Engine.listening(2)
                    }) { Text(stringResource(R.string.share_brainz_connect)) }
                }
            }
            if (lastFM.account.isNotEmpty() || (!privateMode && lastFM.setting < 0)) {
                OutlinedButton(onClick = { failed = false; lastFM.show() }) {
                    Text(if (lastFM.account.isEmpty()) stringResource(R.string.fm_connect)
                        else stringResource(R.string.fm_remove_name, lastFM.account))
                }
            }
            LastFMDialog(lastFM)
            if (failed) Text(stringResource(R.string.share_failed), color = MaterialTheme.colorScheme.error)
            HorizontalDivider()

            SettingSwitch("ReplayGain", stringResource(R.string.setting_replaygain_sub), replayGain) {
                replayGain = it
                Engine.setReplayGain(it)
                prefs.replayGain = if (it) 1 else 0
            }
            SettingSwitch(
                stringResource(R.string.setting_gapless_title),
                stringResource(R.string.setting_gapless_sub),
                gapless,
            ) {
                gapless = it
                Engine.setGapless(it)
                prefs.gapless = if (it) 1 else 0
            }
            var autoplay by remember { mutableStateOf(Engine.autoplay()) }
            SettingSwitch(
                stringResource(R.string.setting_autoplay_title),
                stringResource(R.string.setting_autoplay_sub),
                autoplay,
            ) {
                autoplay = it
                Engine.setAutoplay(it)
            }
            DeezerLinkSwitch()

            HorizontalDivider()

            Column {
                Text(stringResource(R.string.settings_crossfade), style = MaterialTheme.typography.titleMedium)
                Text(
                    if (crossfadeSec <= 0f) stringResource(R.string.common_off)
                    else stringResource(R.string.crossfade_seconds, crossfadeSec.roundToInt()),
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                val crossfadeLabel = stringResource(R.string.settings_crossfade)
                Slider(
                    modifier = Modifier.semantics {
                        contentDescription = crossfadeLabel
                        stateDescription = "%.0f s".format(crossfadeSec)
                    },
                    value = crossfadeSec,
                    onValueChange = { crossfadeSec = it },
                    onValueChangeFinished = {
                        val ms = (crossfadeSec * 1000).toInt()
                        Engine.setCrossfadeMs(ms)
                        prefs.crossfadeMs = ms
                    },
                    valueRange = 0f..12f,
                    steps = 11,
                )
            }

            HorizontalDivider()

            // Raw-stream disk cache budget. media.json is the source of truth and
            // the engine applies a change immediately, including while a track plays.
            Column {
                Text(stringResource(R.string.settings_stream_cache), style = MaterialTheme.typography.titleMedium)
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Text(
                        if (mediaCacheMb <= 0) stringResource(R.string.common_off)
                        else stringResource(R.string.stream_cache_mb, mediaCacheMb),
                        style = MaterialTheme.typography.bodyLarge,
                        modifier = Modifier.weight(1f),
                    )
                    IconButton(
                        enabled = mediaCacheMb > 0,
                        onClick = {
                            applyMediaCache((mediaCacheMb - MEDIA_CACHE_STEP).coerceAtLeast(0))
                        },
                    ) { Icon(Icons.Filled.Remove, contentDescription = stringResource(R.string.cd_decrease)) }
                    IconButton(
                        enabled = mediaCacheMb < MEDIA_CACHE_MAX,
                        onClick = {
                            applyMediaCache((mediaCacheMb + MEDIA_CACHE_STEP).coerceAtMost(MEDIA_CACHE_MAX))
                        },
                    ) { Icon(Icons.Filled.Add, contentDescription = stringResource(R.string.cd_increase)) }
                }
                Text(
                    stringResource(R.string.stream_cache_hint),
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                streamCacheStatusText(cache, mediaCacheMb)?.let { status ->
                    Text(
                        status,
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }

            // Material You (dynamic color) — opt-in, Android 12+ only. Flips the app
            // theme live via the provided setter (also persisted in Prefs).
            if (materialYouSupported) {
                HorizontalDivider()
                val materialYou = LocalMaterialYou.current
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Column(Modifier.weight(1f)) {
                        Text(stringResource(R.string.settings_material_you), style = MaterialTheme.typography.titleMedium)
                        Text(
                            stringResource(R.string.settings_material_you_hint),
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                    Switch(checked = materialYou.enabled, onCheckedChange = { materialYou.set(it) })
                }
            }

            HorizontalDivider()

            SettingAction(
                title = stringResource(R.string.equalizer_title),
                subtitle = stringResource(R.string.settings_eq_sub),
                onClick = onEqualizer,
            )

            HorizontalDivider()

            Text(stringResource(R.string.settings_cached_tracks), style = MaterialTheme.typography.titleMedium)
            if (cache.tracks.isEmpty() && cache.bytes <= 0L) {
                Text(
                    stringResource(R.string.cache_empty),
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            } else {
                cache.tracks.forEach { song ->
                    val title = song.title.ifBlank { song.id }
                    val label = if (song.artist.isBlank()) title else "$title · ${song.artist}"
                    val removeLabel = stringResource(R.string.cache_remove_named, label)
                    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                        Text(label, style = MaterialTheme.typography.bodyLarge, modifier = Modifier.weight(1f))
                        TextButton(
                            onClick = {
                                scope.launch {
                                    if (Engine.removeCachedTrack(song.id)) {
                                        cache = Engine.cacheInfo(cacheOwner)
                                        player.refreshOfflineIds()
                                    }
                                }
                            },
                            modifier = Modifier.semantics { contentDescription = removeLabel },
                        ) { Text(stringResource(R.string.action_remove)) }
                    }
                }
            }
            // bytes stays non-zero while the cache is off and the files remain,
            // and also when bodies have no listed track. Offer Clear either way.
            if (cache.bytes > 0L) {
                OutlinedButton(
                    onClick = { confirmClearCache = true },
                    modifier = Modifier
                        .fillMaxWidth()
                        .semantics { contentDescription = context.getString(R.string.cache_clear) },
                ) { Text(stringResource(R.string.cache_clear)) }
            }

            HorizontalDivider()

            Text(stringResource(R.string.settings_downloads), style = MaterialTheme.typography.titleMedium)
            SettingAction(
                title = stringResource(R.string.download_folder_title),
                subtitle = if (downloadFolder.isBlank()) {
                    stringResource(R.string.download_folder_default) + " · " + defaultFolder
                } else {
                    DownloadStore.folderLabel(downloadFolder)
                },
                trailing = if (downloadFolder.isBlank()) null else {
                    {
                        IconButton(onClick = {
                            // Back to the default folder; release the old grant.
                            runCatching {
                                context.contentResolver.releasePersistableUriPermission(
                                    Uri.parse(downloadFolder),
                                    Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_GRANT_WRITE_URI_PERMISSION,
                                )
                            }
                            prefs.downloadFolder = null
                            downloadFolder = ""
                        }) {
                            Icon(Icons.Filled.RestartAlt, contentDescription = stringResource(R.string.download_folder_reset))
                        }
                    }
                },
                onClick = { folderPicker.launch(null) },
            )

            HorizontalDivider()

            LibraryFilesSection()

            if (account?.premium == false) {
                HorizontalDivider()
                Text(stringResource(R.string.settings_ads), style = MaterialTheme.typography.titleMedium)
                SettingSwitch(
                    stringResource(R.string.setting_disable_ads_title),
                    stringResource(R.string.setting_disable_ads_disclaimer),
                    adsDisabled,
                ) {
                    adsDisabled = it
                    scope.launch { Engine.setAdsDisabled(it) }
                }
            }

            HorizontalDivider()

            Text(stringResource(R.string.settings_sleep_timer), style = MaterialTheme.typography.titleMedium)
            SingleChoiceSegmentedButtonRow(Modifier.fillMaxWidth()) {
                sleepLabels.forEachIndexed { index, label ->
                    SegmentedButton(
                        selected = sleepSelection == index,
                        onClick = {
                            sleepSelection = index
                            when (index) {
                                0 -> Engine.cancelSleepTimer()
                                sleepLabels.lastIndex -> Engine.setSleepTimer(0, endOfTrack = true)
                                else -> Engine.setSleepTimer(label.toInt(), endOfTrack = false)
                            }
                        },
                        shape = SegmentedButtonDefaults.itemShape(index, sleepLabels.size),
                    ) { Text(label) }
                }
            }
            Text(
                sleepDescription(sleepSelection, sleepLabels),
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )

            HorizontalDivider()

            Text(stringResource(R.string.settings_connect), style = MaterialTheme.typography.titleMedium)
            SettingSwitch(
                stringResource(R.string.connect_reachable_title),
                stringResource(R.string.connect_reachable_sub),
                connectHostEnabled,
            ) {
                connectHostEnabled = it
                prefs.connectHostEnabled = it
                Engine.setConnectHostEnabled(it)
            }
            connectHostInfo?.takeIf { it.enabled && it.addr.isNotBlank() }?.let { info ->
                Text(
                    stringResource(R.string.reachable_at, info.addr) +
                        (info.name.takeIf { it.isNotBlank() }?.let { " · $it" } ?: ""),
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
            SettingSwitch(
                stringResource(R.string.connect_require_pairing_title),
                stringResource(R.string.connect_require_pairing_sub),
                requirePairing,
            ) {
                requirePairing = it
                scope.launch {
                    // Not saved: put the switch back on what the engine holds.
                    if (!Engine.setRequirePairing(it)) requirePairing = Engine.requirePairing()
                }
            }

            HorizontalDivider()

            Text(stringResource(R.string.settings_phone_remote), style = MaterialTheme.typography.titleMedium)
            SettingSwitch(
                stringResource(R.string.common_enable),
                stringResource(R.string.phone_remote_sub),
                webRemoteEnabled,
            ) {
                webRemoteEnabled = it
                prefs.phoneRemoteEnabled = it
                Engine.setWebRemoteEnabled(it)
            }
            if (webRemoteEnabled) {
                val info = remoteInfo
                if (info == null) {
                    Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
                        CircularProgressIndicator()
                    }
                } else {
                    Column(
                        Modifier.fillMaxWidth(),
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        Text(
                            stringResource(R.string.phone_remote_scan),
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            textAlign = TextAlign.Center,
                        )
                        val imageBitmap = remember(remoteQR) {
                            remoteQR?.let { bytes ->
                                BitmapFactory.decodeByteArray(bytes, 0, bytes.size)?.asImageBitmap()
                            }
                        }
                        if (imageBitmap != null) {
                            Image(
                                bitmap = imageBitmap,
                                contentDescription = stringResource(R.string.cd_qr_code),
                                modifier = Modifier.size(200.dp),
                            )
                        }
                        Text(
                            info.code,
                            style = MaterialTheme.typography.displaySmall.copy(
                                fontFamily = FontFamily.Monospace,
                            ),
                            textAlign = TextAlign.Center,
                        )
                        if (info.connectCode.isNotEmpty()) {
                            Text(stringResource(R.string.phone_remote_connect_code, info.connectCode))
                        }
                        Text(
                            info.url,
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            textAlign = TextAlign.Center,
                        )
                    }
                }
            }

            HorizontalDivider()

            if (BuildConfig.ENABLE_UPSTREAM_UPDATES) {
                Text(stringResource(R.string.settings_about), style = MaterialTheme.typography.titleMedium)
                SettingAction(
                    title = stringResource(R.string.update_check_title),
                    subtitle = if (checkingUpdate) stringResource(R.string.update_checking) else stringResource(R.string.update_check_sub),
                    enabled = !checkingUpdate,
                    trailing = {
                        if (checkingUpdate) {
                            CircularProgressIndicator(Modifier.size(20.dp), strokeWidth = 2.dp)
                        }
                    },
                    onClick = {
                        checkingUpdate = true
                        scope.launch {
                            val info = Engine.checkUpdate()
                            checkingUpdate = false
                            updateResult = when {
                                info == null -> UpdateCheckResult.Failed
                                info.hasUpdate -> UpdateCheckResult.Available(info)
                                else -> UpdateCheckResult.UpToDate(info.current)
                            }
                        }
                    },
                )

                HorizontalDivider()
            }

            if (account != null) {
                Text(stringResource(R.string.settings_account), style = MaterialTheme.typography.titleMedium)
                Text(account.name, style = MaterialTheme.typography.bodyLarge)
                Text(
                    stringResource(R.string.plan_label, account.offer.ifBlank { "—" }) +
                        (if (account.canHifi) " · HiFi" else if (account.canHq) " · HQ" else ""),
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                // Free accounts stream full tracks at 128 kbps — surface that, and
                // it also explains why the per-track Download action is disabled.
                if (!account.premium) {
                    Text(
                        stringResource(R.string.account_free_hint),
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }
            if (profiles.isNotEmpty()) {
                HorizontalDivider()
                Text(stringResource(R.string.settings_family), style = MaterialTheme.typography.titleMedium)
                Text(
                    stringResource(R.string.family_who),
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                val casting = Engine.connectedDevice().isNotBlank()
                profiles.forEach { profile ->
                    val kids = if (profile.isKid) " · " + stringResource(R.string.profile_kids) else ""
                    val current = if (profile.current) " · " + stringResource(R.string.profile_current) else ""
                    val label = profile.name + kids + current
                    SettingAction(
                        title = label,
                        subtitle = if (profile.current) stringResource(R.string.profile_current) else stringResource(R.string.family_switch),
                        enabled = !profile.current && !casting,
                        onClick = { onSwitchProfile(profile.userId) },
                    )
                }
            }
            OutlinedButton(onClick = onLogout, modifier = Modifier.fillMaxWidth()) {
                Text(stringResource(R.string.action_sign_out))
            }
            Spacer(Modifier.height(24.dp))
        }
    }

    if (BuildConfig.ENABLE_UPSTREAM_UPDATES) when (val result = updateResult) {
        is UpdateCheckResult.UpToDate -> AlertDialog(
            onDismissRequest = { updateResult = null },
            confirmButton = { TextButton(onClick = { updateResult = null }) { Text(stringResource(R.string.action_ok)) } },
            title = { Text(stringResource(R.string.update_uptodate_title)) },
            text = {
                Text(
                    if (result.current.isBlank()) stringResource(R.string.update_latest_generic)
                    else stringResource(R.string.update_latest_named, result.current),
                )
            },
        )

        is UpdateCheckResult.Available -> AlertDialog(
            onDismissRequest = { updateResult = null },
            confirmButton = {
                TextButton(onClick = {
                    updateResult = null
                    runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(result.info.url))) }
                }) { Text(stringResource(R.string.action_download)) }
            },
            dismissButton = { TextButton(onClick = { updateResult = null }) { Text(stringResource(R.string.action_close)) } },
            title = { Text(stringResource(R.string.update_available_title, result.info.latest)) },
            text = {
                Text(
                    result.info.notes.ifBlank { stringResource(R.string.update_available_generic) },
                    modifier = Modifier.verticalScroll(rememberScrollState()),
                )
            },
        )

        UpdateCheckResult.Failed -> AlertDialog(
            onDismissRequest = { updateResult = null },
            confirmButton = { TextButton(onClick = { updateResult = null }) { Text(stringResource(R.string.action_ok)) } },
            title = { Text(stringResource(R.string.update_failed_title)) },
            text = { Text(stringResource(R.string.update_failed_body)) },
        )

        null -> {}
    }

    if (confirmClearCache) {
        AlertDialog(
            onDismissRequest = { confirmClearCache = false },
            confirmButton = {
                TextButton(onClick = {
                    confirmClearCache = false
                    scope.launch {
                        if (Engine.clearMediaCache()) {
                            cache = Engine.cacheInfo(cacheOwner)
                            player.refreshOfflineIds()
                        }
                    }
                }) { Text(stringResource(R.string.cache_clear)) }
            },
            dismissButton = {
                TextButton(onClick = { confirmClearCache = false }) { Text(stringResource(R.string.action_close)) }
            },
            title = { Text(stringResource(R.string.cache_clear_confirm)) },
            text = { Text(stringResource(R.string.cache_clear_body)) },
        )
    }
}

// "On · 212 of 512 MB", how much is still on disk while the cache is off, or
// that a saved budget never opened. configuredMB comes from the engine's own
// report, so the empty value shown before that report arrives does not flash
// "couldn't open" next to the stepper.
@Composable
internal fun streamCacheStatusText(cache: CacheInfo, budgetMb: Int): String? = when {
    cache.enabled -> stringResource(
        R.string.stream_cache_status_on,
        cacheMegabytes(cache.bytes),
        if (cache.attachedMB > 0) cache.attachedMB else budgetMb.coerceAtLeast(0),
    )
    cache.configuredMB > 0 && cache.bytes > 0L -> stringResource(
        R.string.stream_cache_status_not_open_stored,
        cacheMegabytes(cache.bytes),
    )
    cache.configuredMB > 0 -> stringResource(R.string.stream_cache_status_not_open)
    cache.bytes > 0L -> stringResource(
        R.string.stream_cache_status_off_stored,
        cacheMegabytes(cache.bytes),
    )
    else -> null
}

private sealed interface UpdateCheckResult {
    data class UpToDate(val current: String) : UpdateCheckResult
    data class Available(val info: UpdateInfo) : UpdateCheckResult
    data object Failed : UpdateCheckResult
}

@Composable
private fun SettingAction(
    title: String,
    subtitle: String,
    enabled: Boolean = true,
    trailing: @Composable (() -> Unit)? = null,
    onClick: () -> Unit,
) {
    Row(
        Modifier.fillMaxWidth().clickable(enabled = enabled, onClick = onClick),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Column(Modifier.weight(1f)) {
            Text(title, style = MaterialTheme.typography.bodyLarge)
            Text(subtitle, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        if (trailing != null) {
            Spacer(Modifier.width(8.dp))
            trailing()
        }
    }
}

private fun canSelectQuality(account: Account?, index: Int): Boolean = when (index) {
    2 -> account?.canHifi ?: true
    1 -> account?.canHq ?: true
    else -> true
}

@Composable
private fun qualityDescription(level: Int): String = when (level) {
    2 -> stringResource(R.string.quality_desc_flac)
    1 -> stringResource(R.string.quality_desc_high)
    else -> stringResource(R.string.quality_desc_normal)
}

@Composable
private fun sleepDescription(index: Int, labels: List<String>): String = when (index) {
    0 -> stringResource(R.string.sleep_desc_off)
    labels.lastIndex -> stringResource(R.string.sleep_desc_end)
    else -> {
        val minutes = labels[index].toIntOrNull() ?: 0
        pluralStringResource(R.plurals.pauses_in_minutes, minutes, minutes)
    }
}

@Composable
private fun FilterSetting(model: AIContentSetting) {
    val shown = model.state ?: return
    val enabled = shown.enabled
    val action = if (enabled == null) Modifier else Modifier.toggleable(
        value = enabled, role = Role.Switch,
        onValueChange = { model.change(shown, it) },
    )
    Row(Modifier.fillMaxWidth().then(action).padding(vertical = 4.dp), verticalAlignment = Alignment.CenterVertically) {
        Column(Modifier.weight(1f).padding(end = 8.dp)) {
            Text(stringResource(R.string.ai_filter_title), style = MaterialTheme.typography.bodyLarge)
            Text(
                stringResource(shown.message),
                modifier = Modifier.semantics { liveRegion = LiveRegionMode.Polite },
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
        when {
            enabled != null -> Switch(checked = enabled, onCheckedChange = null)
            shown.waiting -> CircularProgressIndicator(Modifier.size(24.dp))
            else -> TextButton(onClick = { model.refresh(shown) }) { Text(stringResource(R.string.action_refresh)) }
        }
    }
}

@Composable
private fun SettingSwitch(title: String, subtitle: String, checked: Boolean, onChange: (Boolean) -> Unit) {
    // The row is the control: one target, read as one switch with its title.
    Row(
        Modifier
            .fillMaxWidth()
            .toggleable(value = checked, role = Role.Switch, onValueChange = onChange)
            .padding(vertical = 4.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Column(Modifier.weight(1f)) {
            Text(title, style = MaterialTheme.typography.bodyLarge)
            Text(subtitle, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        Switch(checked = checked, onCheckedChange = null)
    }
}

/** Phone only. The alias is absent on TV, so the switch stays hidden there.
 *  The manifest leaves it disabled: the default component state is off. */
@Composable
private fun DeezerLinkSwitch() {
    val context = LocalContext.current
    val component = remember {
        ComponentName(context.packageName, context.packageName + ".DeezerLinkAlias")
    }
    val exists = remember {
        runCatching {
            context.packageManager.getActivityInfo(
                component,
                PackageManager.MATCH_DISABLED_COMPONENTS,
            )
        }.isSuccess
    }
    if (!exists) return
    var enabled by remember {
        mutableStateOf(
            context.packageManager.getComponentEnabledSetting(component) ==
                PackageManager.COMPONENT_ENABLED_STATE_ENABLED,
        )
    }
    SettingSwitch(
        stringResource(R.string.setting_open_links),
        stringResource(R.string.setting_open_links_sub),
        enabled,
    ) { on ->
        enabled = on
        context.packageManager.setComponentEnabledSetting(
            component,
            if (on) {
                PackageManager.COMPONENT_ENABLED_STATE_ENABLED
            } else {
                PackageManager.COMPONENT_ENABLED_STATE_DISABLED
            },
            PackageManager.DONT_KILL_APP,
        )
    }
}
