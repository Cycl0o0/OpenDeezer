package fr.cyclooo.opendeezer.tv

import fr.cyclooo.opendeezer.rememberLastFMLogin
import fr.cyclooo.opendeezer.LastFMDialog
import androidx.compose.runtime.mutableIntStateOf
import fr.cyclooo.opendeezer.rememberAIContentSetting
import fr.cyclooo.opendeezer.RecommendationButton
import androidx.compose.runtime.collectAsState
import fr.cyclooo.opendeezer.DownloadNetwork
import android.graphics.BitmapFactory
import fr.cyclooo.opendeezer.LocalShelf
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Check
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.scale
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.input.key.KeyEventType
import androidx.compose.ui.input.key.key
import androidx.compose.ui.input.key.onKeyEvent
import androidx.compose.ui.input.key.type
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.ProgressBarRangeInfo
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.disabled
import androidx.compose.ui.semantics.progressBarRangeInfo
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.setProgress
import androidx.compose.ui.semantics.toggleableState
import androidx.compose.ui.state.ToggleableState
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import fr.cyclooo.opendeezer.AppViewModel
import fr.cyclooo.opendeezer.BuildConfig
import fr.cyclooo.opendeezer.R
import fr.cyclooo.opendeezer.data.Prefs
import fr.cyclooo.opendeezer.engine.CacheInfo
import fr.cyclooo.opendeezer.engine.ConnectDevice
import fr.cyclooo.opendeezer.engine.Engine
import fr.cyclooo.opendeezer.engine.Listener
import fr.cyclooo.opendeezer.engine.WebRemoteInfo
import fr.cyclooo.opendeezer.player.PlayerController
import fr.cyclooo.opendeezer.ui.components.deviceTypeLabel
import fr.cyclooo.opendeezer.ui.screens.PairingOutcome
import fr.cyclooo.opendeezer.ui.screens.TAILNET_ADDRESS_EXAMPLE
import fr.cyclooo.opendeezer.ui.screens.streamCacheStatusText
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import fr.cyclooo.opendeezer.ui.screens.pairAndConnect
import fr.cyclooo.opendeezer.ui.screens.pairingCodeDigits
import fr.cyclooo.opendeezer.ui.screens.pairingText
import fr.cyclooo.opendeezer.ui.screens.tailnetState
import kotlinx.coroutines.launch

/**
 * TV settings: audio, OpenDeezer Connect (make this device reachable + phone
 * remote + play-on other devices), update check and account. Everything is
 * D-pad focusable; toggles flip on the centre button.
 */
@Composable
fun TvSettingsScreen(vm: AppViewModel, player: PlayerController) {
    val filter = rememberAIContentSetting(vm)
    val lastFM = rememberLastFMLogin(vm)
    var privateMode by remember(lastFM) { mutableStateOf(Engine.listening(0) == 1) }
    var sharingFailed by remember(lastFM) { mutableStateOf(false) }
    LastFMDialog(lastFM)
    val account = vm.account
    val onLogout = { vm.logout() }
    val context = LocalContext.current
    val prefs = remember(context) { Prefs(context) }
    val scope = rememberCoroutineScope()

    val data by DownloadNetwork.settings.collectAsState()
    var replayGain by remember { mutableStateOf(Engine.replayGain()) }
    var gapless by remember { mutableStateOf(Engine.gapless()) }
    var mediaCacheMb by remember { mutableStateOf(Engine.mediaCacheMB()) }
    var sleepSel by remember {
        mutableStateOf(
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
    // EQ state lives engine-side (persisted there, shared with every client);
    // read once on entry, mirror edits locally.
    val eqInit = remember { Engine.eqState() }
    var eqEnabled by remember { mutableStateOf(eqInit?.enabled ?: false) }
    var eqMono by remember { mutableStateOf(eqInit?.mono ?: false) }
    var eqPreset by remember { mutableStateOf(eqInit?.preset ?: "flat") }
    val eqGains = remember { mutableStateListOf<Double>().apply { addAll(eqInit?.gainsDb ?: List(10) { 0.0 }) } }
    var connectHost by remember { mutableStateOf(Engine.connectHostInfo()?.enabled ?: false) }
    var connectAddr by remember { mutableStateOf(Engine.connectHostInfo()?.addr.orEmpty()) }
    var phoneRemote by remember { mutableStateOf(Engine.webRemoteInfo()?.enabled ?: false) }
    var remoteInfo by remember { mutableStateOf<WebRemoteInfo?>(null) }
    var remoteQr by remember { mutableStateOf<ByteArray?>(null) }
    var devices by remember { mutableStateOf<List<ConnectDevice>?>(null) }
    var scanning by remember { mutableStateOf(false) }
    var connected by remember { mutableStateOf(Engine.connectedDevice()) }
    var updateText by remember { mutableStateOf("") }
    var profiles by remember { mutableStateOf<List<Listener>>(emptyList()) }
    val cacheOwner = LocalShelf.current?.listener.orEmpty()
    var cache by remember(cacheOwner) { mutableStateOf(CacheInfo.EMPTY) }
    fun applyMediaCache(mb: Int) {
        scope.launch {
            val ok = withContext(Dispatchers.IO) { Engine.setMediaCacheMB(mb) }
            if (!ok) return@launch
            mediaCacheMb = mb
            cache = Engine.cacheInfo(cacheOwner)
            player.refreshOfflineIds()
        }
    }
    // Address of the device whose connect failed for lack of pairing; its row
    // shows the code prompt while this is set.
    var pairingAddr by remember { mutableStateOf<String?>(null) }
    var addingPlayer by remember { mutableStateOf(false) }
    // Engine-side setting (saved there, not in Prefs); read when the screen opens.
    var requirePairing by remember { mutableStateOf(false) }
    var confirmClearCache by remember { mutableStateOf(false) }

    LaunchedEffect(Unit) {
        profiles = Engine.profiles()
    }
    LaunchedEffect(cacheOwner) {
        if (cacheOwner.isNotEmpty()) cache = Engine.cacheInfo(cacheOwner)
    }
    LaunchedEffect(Unit) { requirePairing = Engine.requirePairing() }

    fun rescanDevices() {
        if (scanning) return
        scanning = true
        scope.launch {
            try {
                devices = Engine.discoverDevices(700L)
                connected = Engine.connectedDevice()
            } finally {
                scanning = false
            }
        }
    }

    LaunchedEffect(phoneRemote) {
        if (phoneRemote) {
            remoteInfo = Engine.webRemoteInfo()
            remoteQr = Engine.webRemoteQRPng()
        } else {
            remoteInfo = null; remoteQr = null
        }
    }

    LazyColumn(
        Modifier.fillMaxSize().padding(start = 48.dp, end = 48.dp, top = 40.dp, bottom = 40.dp),
        verticalArrangement = Arrangement.spacedBy(26.dp),
    ) {
        item {
            Text(
                stringResource(R.string.settings_title),
                style = MaterialTheme.typography.headlineMedium,
                fontWeight = FontWeight.Black,
                color = Color.White,
            )
        }

        // ---- Audio ----
        item { TvSectionTitle(stringResource(R.string.tv_section_audio)) }
        item {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text(stringResource(R.string.data_tv_quality), color = Color.White, style = MaterialTheme.typography.titleMedium)
                Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                    listOf(stringResource(R.string.quality_normal), stringResource(R.string.quality_high), "HiFi").forEachIndexed { i, label ->
                        val allowed = when (i) {
                            2 -> account?.canHifi ?: true
                            1 -> account?.canHq ?: true
                            else -> true
                        }
                        TvChoicePill(label, selected = data.wifi == i, enabled = allowed) {
                            DownloadNetwork.update(wifi = i)
                        }
                    }
                }
                if (account != null && !account.canHifi) {
                    Text(
                        if (account.canHq) stringResource(R.string.tv_hifi_needs_plan) else stringResource(R.string.tv_high_hifi_needs_plan),
                        color = TvPalette.TextDim,
                        style = MaterialTheme.typography.bodySmall,
                    )
                }
            }
        }
        item {
            Text(stringResource(R.string.data_next), color = TvPalette.TextDim, style = MaterialTheme.typography.bodySmall)
        }
        item {
            TvToggleRow(
                stringResource(R.string.data_tv_only),
                stringResource(R.string.data_wifi_hint),
                data.wifiOnly,
            ) { DownloadNetwork.update(wifiOnly = it) }
        }
        item {
            filter.state?.let { shown ->
                // Keep the focus node in place when a D-pad click starts I/O.
                // Replacing it can send a repeated press to a nearby setting.
                TvToggleRow(
                    title = stringResource(R.string.ai_filter_title),
                    subtitle = stringResource(shown.message),
                    checked = shown.enabled,
                    refresh = if (shown.waiting) null else ({ filter.refresh(shown) }),
                ) { filter.change(shown, it) }
            }
        }
        item { RecommendationButton(tv = true) }
        item { TvSectionTitle(stringResource(R.string.share_privacy)) }
        item {
            TvToggleRow(stringResource(R.string.share_private), stringResource(R.string.share_private_hint), privateMode) {
                lastFM.close()
                sharingFailed = !Engine.setListening(0, it)
                privateMode = Engine.listening(0) == 1
            }
        }
        if (!privateMode) {
            item {
                if (lastFM.setting >= 0) {
                    TvToggleRow("Last.fm", stringResource(R.string.share_scrobbles), lastFM.setting == 1) {
                        sharingFailed = !lastFM.toggle(it)
                    }
                }
            }
            item {
                var state by remember(lastFM) { mutableIntStateOf(Engine.listening(2)) }
                if (state >= 0) {
                    TvToggleRow("ListenBrainz", stringResource(R.string.share_scrobbles), state == 1) {
                        sharingFailed = !Engine.setListening(2, it)
                        state = Engine.listening(2)
                    }
                }
            }
        }
        if (lastFM.account.isNotEmpty() || (!privateMode && lastFM.setting < 0)) {
            item {
                TvActionRow(
                    stringResource(if (lastFM.account.isEmpty()) R.string.fm_connect else R.string.fm_disconnect),
                    lastFM.account.ifEmpty { stringResource(R.string.fm_browser) },
                ) {
                    sharingFailed = false
                    lastFM.show()
                }
            }
        }
        if (sharingFailed) item { Text(stringResource(R.string.share_failed), color = TvPalette.TextDim) }
        item {
            TvToggleRow("ReplayGain", stringResource(R.string.setting_replaygain_sub), replayGain) {
                replayGain = it; Engine.setReplayGain(it); prefs.replayGain = if (it) 1 else 0
            }
        }
        item {
            TvToggleRow(stringResource(R.string.setting_gapless_title), stringResource(R.string.setting_gapless_sub), gapless) {
                gapless = it; Engine.setGapless(it); prefs.gapless = if (it) 1 else 0
            }
        }
        item {
            var autoplay by remember { mutableStateOf(Engine.autoplay()) }
            TvToggleRow(stringResource(R.string.setting_autoplay_title), stringResource(R.string.setting_autoplay_sub), autoplay) {
                autoplay = it
                Engine.setAutoplay(it)
            }
        }
        item {
            // Raw-stream disk cache budget (MB). The engine applies it immediately.
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text(stringResource(R.string.settings_stream_cache), color = Color.White, style = MaterialTheme.typography.titleMedium)
                Row(horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically) {
                    TvChoicePill("−128", selected = false, enabled = mediaCacheMb > 0) {
                        applyMediaCache((mediaCacheMb - 128).coerceAtLeast(0))
                    }
                    Text(
                        if (mediaCacheMb <= 0) stringResource(R.string.common_off) else stringResource(R.string.stream_cache_mb, mediaCacheMb),
                        color = Color.White,
                        style = MaterialTheme.typography.titleMedium,
                    )
                    TvChoicePill("+128", selected = false, enabled = mediaCacheMb < 4096) {
                        applyMediaCache((mediaCacheMb + 128).coerceAtMost(4096))
                    }
                }
                Text(stringResource(R.string.stream_cache_hint), color = TvPalette.TextDim, style = MaterialTheme.typography.bodySmall)
                streamCacheStatusText(cache, mediaCacheMb)?.let { status ->
                    Text(status, color = TvPalette.TextDim, style = MaterialTheme.typography.bodySmall)
                }
            }
        }
        item { TvSectionTitle(stringResource(R.string.settings_cached_tracks)) }
        if (cache.tracks.isEmpty() && cache.bytes <= 0L) {
            item { Text(stringResource(R.string.cache_empty), color = TvPalette.TextDim) }
        } else {
            cache.tracks.forEach { song ->
                val title = song.title.ifBlank { song.id }
                val label = if (song.artist.isBlank()) title else "$title · ${song.artist}"
                item(key = "cache-${song.id}") {
                    TvActionRow(label, stringResource(R.string.action_remove)) {
                        scope.launch {
                            if (Engine.removeCachedTrack(song.id)) {
                                cache = Engine.cacheInfo(cacheOwner)
                                player.refreshOfflineIds()
                            }
                        }
                    }
                }
            }
        }
        if (cache.bytes > 0L) {
            item {
                if (confirmClearCache) {
                    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        Text(stringResource(R.string.cache_clear_body), color = TvPalette.TextDim)
                        Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                            TvPill(stringResource(R.string.cache_clear), onClick = {
                                confirmClearCache = false
                                scope.launch {
                                    if (Engine.clearMediaCache()) {
                                        cache = Engine.cacheInfo(cacheOwner)
                                        player.refreshOfflineIds()
                                    }
                                }
                            })
                            TvPill(stringResource(R.string.action_close), onClick = { confirmClearCache = false })
                        }
                    }
                } else {
                    TvActionRow(stringResource(R.string.cache_clear), stringResource(R.string.cache_clear_confirm)) {
                        confirmClearCache = true
                    }
                }
            }
        }
        item {
            val labels = listOf(stringResource(R.string.common_off), "15", "30", "45", "60", stringResource(R.string.sleep_end))
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text(stringResource(R.string.settings_sleep_timer), color = Color.White, style = MaterialTheme.typography.titleMedium)
                Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                    labels.forEachIndexed { i, label ->
                        TvChoicePill(label, selected = sleepSel == i, enabled = true) {
                            sleepSel = i
                            when (i) {
                                0 -> Engine.cancelSleepTimer()
                                labels.lastIndex -> Engine.setSleepTimer(0, endOfTrack = true)
                                else -> Engine.setSleepTimer(label.toInt(), endOfTrack = false)
                            }
                        }
                    }
                }
                Text(
                    when (sleepSel) {
                        0 -> stringResource(R.string.sleep_desc_off)
                        labels.lastIndex -> stringResource(R.string.sleep_desc_end)
                        else -> {
                            val minutes = labels[sleepSel].toIntOrNull() ?: 0
                            pluralStringResource(R.plurals.pauses_in_minutes, minutes, minutes)
                        }
                    },
                    color = TvPalette.TextDim,
                    style = MaterialTheme.typography.bodySmall,
                )
            }
        }

        // ---- Equalizer ----
        item { TvSectionTitle(stringResource(R.string.equalizer_title)) }
        item {
            TvToggleRow(stringResource(R.string.common_enable), stringResource(R.string.eq_enable_sub), eqEnabled) {
                eqEnabled = it
                Engine.setEqEnabled(it)
            }
        }
        item {
            TvToggleRow(stringResource(R.string.eq_mono_title), stringResource(R.string.eq_mono_sub), eqMono) {
                eqMono = it
                Engine.setEqMono(it)
            }
        }
        eqInit?.takeIf { it.presets.isNotEmpty() }?.let { eq ->
            item {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(stringResource(R.string.eq_preset), color = Color.White, style = MaterialTheme.typography.titleMedium)
                    eq.presets.chunked(5).forEach { row ->
                        Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                            row.forEach { name ->
                                TvChoicePill(eqPresetLabel(name), selected = eqPreset == name, enabled = true) {
                                    Engine.setEqPreset(name)
                                    // Re-read: the preset rewrites all bands.
                                    Engine.eqState()?.let { st ->
                                        eqPreset = st.preset
                                        eqGains.clear()
                                        eqGains.addAll(st.gainsDb)
                                    }
                                }
                            }
                        }
                    }
                    Text(
                        if (eqPreset == "custom") stringResource(R.string.eq_custom_edited) else stringResource(R.string.eq_adjust_hint),
                        color = TvPalette.TextDim,
                        style = MaterialTheme.typography.bodySmall,
                    )
                }
            }
            item {
                Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    eq.bands.forEachIndexed { i, hz ->
                        TvEqBandRow(
                            label = if (hz >= 1000) "${(hz / 1000).toInt()} kHz" else "${hz.toInt()} Hz",
                            gainDb = eqGains.getOrElse(i) { 0.0 },
                        ) { delta ->
                            val v = (eqGains.getOrElse(i) { 0.0 } + delta).coerceIn(-12.0, 12.0)
                            eqGains[i] = v
                            // The engine flips to "custom" on band edits; mirror it.
                            eqPreset = "custom"
                            Engine.setEqBand(i, v)
                        }
                    }
                }
            }
        }

        // ---- OpenDeezer Connect ----
        item { TvSectionTitle(stringResource(R.string.settings_connect)) }
        item {
            TvToggleRow(
                stringResource(R.string.connect_reachable_title),
                if (connectHost && connectAddr.isNotBlank()) stringResource(R.string.reachable_at, connectAddr) else stringResource(R.string.tv_connect_reachable_sub),
                connectHost,
            ) {
                connectHost = it
                prefs.connectHostEnabled = it
                Engine.setConnectHostEnabled(it)
                connectAddr = Engine.connectHostInfo()?.addr.orEmpty()
            }
        }
        item {
            TvToggleRow(
                stringResource(R.string.connect_require_pairing_title),
                stringResource(R.string.connect_require_pairing_sub),
                requirePairing,
            ) {
                requirePairing = it
                scope.launch {
                    // Not saved: put the toggle back on what the engine holds.
                    if (!Engine.setRequirePairing(it)) requirePairing = Engine.requirePairing()
                }
            }
        }
        item {
            TvToggleRow(
                stringResource(R.string.tv_phone_remote),
                stringResource(R.string.tv_phone_remote_sub),
                phoneRemote,
            ) {
                phoneRemote = it
                prefs.phoneRemoteEnabled = it
                Engine.setWebRemoteEnabled(it)
            }
        }
        if (phoneRemote) {
            item {
                val info = remoteInfo
                if (info == null) {
                    CircularProgressIndicator()
                } else {
                    Row(horizontalArrangement = Arrangement.spacedBy(20.dp), verticalAlignment = Alignment.CenterVertically) {
                        val bmp = remember(remoteQr) {
                            remoteQr?.let { b -> BitmapFactory.decodeByteArray(b, 0, b.size)?.asImageBitmap() }
                        }
                        if (bmp != null) {
                            Box(Modifier.size(160.dp).clip(RoundedCornerShape(12.dp)).background(Color.White).padding(8.dp)) {
                                Image(bitmap = bmp, contentDescription = stringResource(R.string.cd_remote_qr), modifier = Modifier.fillMaxSize())
                            }
                        }
                        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                            Text(stringResource(R.string.tv_remote_scan), color = TvPalette.TextDim)
                            if (info.connectCode.isNotEmpty()) {
                                Text(stringResource(R.string.phone_remote_connect_code, info.connectCode), color = Color.White)
                            }
                            Text(info.code, color = Color.White, fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.headlineSmall)
                            Text(info.url, color = TvPalette.TextDim, style = MaterialTheme.typography.bodyMedium)
                        }
                    }
                }
            }
        }
        item {
            TvActionRow(
                stringResource(R.string.tv_play_on_device),
                when {
                    scanning -> stringResource(R.string.tv_searching_network)
                    connected.isNotBlank() -> stringResource(R.string.connected_to, connected.removePrefix("https://"))
                    else -> stringResource(R.string.tv_playing_here)
                },
            ) { rescanDevices() }
        }
        if (scanning && devices == null) {
            item { Box(Modifier.padding(start = 12.dp)) { CircularProgressIndicator() } }
        }
        devices?.let { list ->
            item {
                Column(Modifier.padding(start = 12.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    TvDeviceRow(stringResource(R.string.connect_this_device), stringResource(R.string.device_self_tv), connected.isBlank()) {
                        scope.launch { Engine.disconnectDevice(); connected = "" }
                    }
                    if (list.isEmpty()) {
                        Text(stringResource(R.string.tv_no_other_devices), color = TvPalette.TextDim, modifier = Modifier.padding(8.dp))
                    } else list.forEach { d ->
                        val about = if (d.tailnet) stringResource(tailnetState(d))
                        else listOfNotNull(deviceTypeLabel(d), d.version.ifBlank { null }?.let { "v$it" }).joinToString(" · ")
                        val name = d.name.ifBlank { d.addr }
                        val remove: (() -> Unit)? = if (d.tailnet) ({
                            scope.launch {
                                Engine.removeTailnetPlayer(d.addr)
                                devices = devices?.filterNot { it.addr == d.addr }
                            }
                        }) else null
                        TvDeviceRow(name, about, connected == d.addr, remove) {
                            if (d.reachable) scope.launch {
                                pairingAddr = null
                                if (Engine.connectDevice(d.addr)) {
                                    connected = Engine.connectedDevice()
                                } else if (Engine.connectNeedsPairing()) {
                                    pairingAddr = d.addr
                                }
                            }
                        }
                        if (pairingAddr == d.addr) {
                            TvPairingPrompt(
                                addr = d.addr,
                                onConnected = {
                                    pairingAddr = null
                                    connected = Engine.connectedDevice()
                                },
                                onDismiss = { pairingAddr = null },
                            )
                        }
                    }
                    if (list.any { it.tailnet }) {
                        Text(stringResource(R.string.connect_tailnet_note), color = TvPalette.TextDim, modifier = Modifier.padding(8.dp))
                    }
                    if (addingPlayer) {
                        TvAddPlayerPrompt(
                            onAdded = {
                                addingPlayer = false
                                rescanDevices()
                            },
                            onDismiss = { addingPlayer = false },
                        )
                    } else {
                        TvDeviceRow(stringResource(R.string.connect_tailnet_add), stringResource(R.string.connect_tailnet_add_body), selected = false) {
                            addingPlayer = true
                        }
                    }
                    TvDeviceRow(if (scanning) stringResource(R.string.tv_searching) else stringResource(R.string.tv_rescan), stringResource(R.string.tv_rescan_sub), selected = false) { rescanDevices() }
                }
            }
        }

        // ---- About ----
        if (BuildConfig.ENABLE_UPSTREAM_UPDATES) {
            item { TvSectionTitle(stringResource(R.string.settings_about)) }
            item {
                TvActionRow(stringResource(R.string.update_check_title), updateText.ifBlank { stringResource(R.string.update_check_sub) }) {
                    updateText = context.getString(R.string.update_checking)
                    scope.launch {
                        val info = Engine.checkUpdate()
                        updateText = when {
                            info == null -> context.getString(R.string.tv_update_failed)
                            info.hasUpdate -> context.getString(R.string.tv_update_available, info.latest)
                            else -> context.getString(R.string.tv_up_to_date, info.current)
                        }
                    }
                }
            }
        }

        // ---- Account ----
        if (account != null) {
            item { TvSectionTitle(stringResource(R.string.settings_account)) }
            item {
                Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Text(account.name, color = Color.White, style = MaterialTheme.typography.titleLarge)
                    Text(
                        stringResource(R.string.plan_label, account.offer.ifBlank { "—" }) +
                            (if (account.canHifi) " · HiFi" else if (account.canHq) " · HQ" else ""),
                        color = TvPalette.TextDim,
                    )
                }
            }
            if (profiles.isNotEmpty()) {
                item { TvSectionTitle(stringResource(R.string.settings_family)) }
                item {
                    Text(stringResource(R.string.family_who), color = TvPalette.TextDim)
                }
                val casting = connected.isNotBlank()
                profiles.forEach { profile ->
                    item(key = "profile-${profile.userId}") {
                        val kids = if (profile.isKid) " · " + stringResource(R.string.profile_kids) else ""
                        val current = if (profile.current) " · " + stringResource(R.string.profile_current) else ""
                        TvActionRow(profile.name + kids + current, if (profile.current) stringResource(R.string.profile_current) else stringResource(R.string.family_switch)) {
                            if (!profile.current && !casting) vm.switchProfile(profile.userId)
                        }
                    }
                }
            }
            item { TvPill(stringResource(R.string.action_sign_out), onClick = onLogout) }
        }
        item { Spacer(Modifier.height(20.dp)) }
    }
}

@Composable
internal fun TvSectionTitle(text: String) {
    Text(
        text.uppercase(),
        style = MaterialTheme.typography.titleSmall,
        fontWeight = FontWeight.Bold,
        color = TvPalette.Accent,
        modifier = Modifier.padding(top = 6.dp),
    )
}

@Composable
private fun TvToggleRow(
    title: String,
    subtitle: String,
    checked: Boolean?,
    refresh: (() -> Unit)? = null,
    onToggle: (Boolean) -> Unit,
) {
    TvFocusRow(
        checked = checked,
        waiting = checked == null && refresh == null,
        onClick = { if (checked != null) onToggle(!checked) else refresh?.invoke() },
    ) { focused ->
        Column(Modifier.weight(1f)) {
            Text(title, color = if (focused) Color.White else TvPalette.TextDim, style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
            Text(subtitle, color = TvPalette.TextDim, style = MaterialTheme.typography.bodyMedium)
        }
        if (checked != null) {
            val on = checked
            Box(
                Modifier
                    // Already spoken as the state of the row.
                    .clearAndSetSemantics {}
                    .width(70.dp).height(34.dp)
                    .clip(RoundedCornerShape(17.dp))
                    .background(if (on) TvPalette.Purple else Color.White.copy(alpha = 0.15f)),
                contentAlignment = if (on) Alignment.CenterEnd else Alignment.CenterStart,
            ) {
                Text(
                    if (on) stringResource(R.string.tv_toggle_on) else stringResource(R.string.tv_toggle_off),
                    color = if (on) Color.White else TvPalette.TextDim,
                    style = MaterialTheme.typography.labelMedium,
                    fontWeight = FontWeight.Bold,
                    modifier = Modifier.padding(horizontal = 12.dp),
                )
            }
        } else if (refresh != null) {
            Text(
                stringResource(R.string.action_refresh),
                color = if (focused) Color.White else TvPalette.TextDim,
                style = MaterialTheme.typography.labelLarge,
            )
        }
    }
}

@Composable
private fun TvActionRow(title: String, subtitle: String, onClick: () -> Unit) {
    TvFocusRow(onClick = onClick) { focused ->
        Column(Modifier.weight(1f)) {
            Text(title, color = if (focused) Color.White else TvPalette.TextDim, style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
            Text(subtitle, color = TvPalette.TextDim, style = MaterialTheme.typography.bodyMedium)
        }
    }
}

@Composable
private fun TvDeviceRow(title: String, subtitle: String, selected: Boolean, onRemove: (() -> Unit)? = null, onClick: () -> Unit) {
    Row(horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically) {
        Box(Modifier.weight(1f)) {
            TvFocusRow(onClick = onClick, selected = selected) { focused ->
                Column(Modifier.weight(1f)) {
                    Text(title, color = if (focused || selected) Color.White else TvPalette.TextDim, style = MaterialTheme.typography.titleMedium)
                    if (subtitle.isNotBlank()) Text(subtitle, color = TvPalette.TextDim, style = MaterialTheme.typography.bodySmall)
                }
                if (selected) Icon(Icons.Filled.Check, contentDescription = null, tint = TvPalette.Accent)
            }
        }
        if (onRemove != null) {
            TvPill(stringResource(R.string.action_remove), onClick = onRemove, description = stringResource(R.string.connect_tailnet_remove, title))
        }
    }
}

/** Asks for the address of a player in the tailnet, in place like [TvPairingPrompt]. */
@Composable
private fun TvAddPlayerPrompt(onAdded: () -> Unit, onDismiss: () -> Unit) {
    val scope = rememberCoroutineScope()
    var address by remember { mutableStateOf("") }
    var refused by remember { mutableStateOf(false) }

    fun submit() {
        if (address.isBlank()) return
        scope.launch { if (Engine.addTailnetPlayer(address)) onAdded() else refused = true }
    }

    Column(
        Modifier.padding(horizontal = 16.dp, vertical = 8.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        Text(stringResource(R.string.connect_tailnet_add_body), color = TvPalette.TextDim)
        OutlinedTextField(
            value = address,
            onValueChange = {
                address = it
                refused = false
            },
            label = { Text(stringResource(R.string.connect_tailnet_address)) },
            placeholder = { Text(TAILNET_ADDRESS_EXAMPLE) },
            isError = refused,
            singleLine = true,
            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri, imeAction = ImeAction.Done),
            keyboardActions = KeyboardActions(onDone = { submit() }),
            modifier = Modifier.width(560.dp),
        )
        if (refused) {
            Text(stringResource(R.string.connect_tailnet_refused), color = MaterialTheme.colorScheme.error)
        }
        Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            TvPill(stringResource(R.string.action_ok), onClick = { submit() })
            TvPill(stringResource(R.string.action_close), onClick = onDismiss)
        }
    }
}

/**
 * Inline pairing prompt under the device that asked for it: a code field and
 * pills, so it works with a D-pad like the ARL field on the sign-in screen.
 * A refused code leaves the prompt open for another try.
 */
@Composable
private fun TvPairingPrompt(addr: String, onConnected: () -> Unit, onDismiss: () -> Unit) {
    val scope = rememberCoroutineScope()
    var code by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var rejected by remember { mutableStateOf(false) }

    fun submit() {
        if (busy || code.isEmpty()) return
        busy = true
        rejected = false
        scope.launch {
            when (pairAndConnect(addr, code)) {
                PairingOutcome.CONNECTED -> onConnected()
                PairingOutcome.CODE_REJECTED -> {
                    rejected = true
                    busy = false
                }
                // Paired, but the connect failed for another reason: back to
                // the device list, like any failed connect.
                PairingOutcome.CONNECT_FAILED -> onDismiss()
            }
        }
    }

    Column(
        Modifier.padding(horizontal = 16.dp, vertical = 8.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        Text(
            stringResource(R.string.connect_pairing_title),
            color = Color.White,
            style = MaterialTheme.typography.titleMedium,
            fontWeight = FontWeight.SemiBold,
        )
        Text(stringResource(pairingText(addr, false)), color = TvPalette.TextDim)
        OutlinedTextField(
            value = code,
            onValueChange = { code = pairingCodeDigits(it) },
            singleLine = true,
            // Read-only rather than disabled while pairing, so D-pad focus stays here.
            readOnly = busy,
            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number, imeAction = ImeAction.Done),
            keyboardActions = KeyboardActions(onDone = { submit() }),
            modifier = Modifier.width(240.dp),
        )
        if (rejected) {
            Text(stringResource(pairingText(addr, true)), color = MaterialTheme.colorScheme.error)
        }
        Row(horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically) {
            TvPill(stringResource(R.string.action_ok), onClick = { submit() })
            TvPill(stringResource(R.string.action_close), onClick = onDismiss)
            if (busy) CircularProgressIndicator(Modifier.size(24.dp), color = TvPalette.Purple, strokeWidth = 2.dp)
        }
    }
}

// "bass-boost" -> "Bass Boost".
private fun eqPresetLabel(name: String): String =
    name.split('-').joinToString(" ") { part -> part.replaceFirstChar { it.uppercase() } }

/**
 * One EQ band: a focusable row whose D-pad LEFT/RIGHT adjusts the gain by
 * 1 dB (consumed, so focus stays put; up/down still moves between rows).
 */
@Composable
private fun TvEqBandRow(label: String, gainDb: Double, onAdjust: (Double) -> Unit) {
    var focused by remember { mutableStateOf(false) }
    Row(
        Modifier
            .fillMaxWidth()
            .onFocusChanged { focused = it.isFocused }
            .onKeyEvent { ev ->
                if (ev.type != KeyEventType.KeyDown) return@onKeyEvent false
                when (ev.key) {
                    Key.DirectionLeft -> {
                        onAdjust(-1.0); true
                    }
                    Key.DirectionRight -> {
                        onAdjust(1.0); true
                    }
                    else -> false
                }
            }
            .clip(RoundedCornerShape(8.dp))
            .background(if (focused) TvPalette.Purple.copy(alpha = 0.16f) else Color.Transparent)
            .clickable(onClick = {}) // focus target only; left/right adjusts
            .semantics {
                progressBarRangeInfo = ProgressBarRangeInfo(gainDb.toFloat(), -12f..12f, 23)
                setProgress { target -> onAdjust(target - gainDb); true }
            }
            .padding(horizontal = 16.dp, vertical = 6.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(16.dp),
    ) {
        Text(
            label,
            color = if (focused) Color.White else TvPalette.TextDim,
            style = MaterialTheme.typography.bodyMedium,
            modifier = Modifier.width(72.dp),
        )
        Box(
            Modifier
                .weight(1f)
                .height(10.dp)
                .clip(RoundedCornerShape(5.dp))
                .background(Color.White.copy(alpha = 0.10f)),
        ) {
            val frac = ((gainDb + 12.0) / 24.0).toFloat().coerceIn(0f, 1f)
            Box(
                Modifier
                    .fillMaxWidth(frac)
                    .fillMaxHeight()
                    .clip(RoundedCornerShape(5.dp))
                    .background(if (focused) TvPalette.Purple else TvPalette.Purple.copy(alpha = 0.5f)),
            )
        }
        Text(
            "%+.0f dB".format(gainDb),
            color = if (focused) Color.White else TvPalette.TextDim,
            fontFamily = FontFamily.Monospace,
            style = MaterialTheme.typography.bodyMedium,
            modifier = Modifier.width(64.dp),
        )
    }
}

/**
 * A focusable settings row: highlights its background on focus. For screen
 * readers, [checked] makes it a switch, [selected] one choice of several, and
 * [waiting] a row that takes no press now.
 */
@Composable
private fun TvFocusRow(
    onClick: () -> Unit,
    checked: Boolean? = null,
    selected: Boolean? = null,
    waiting: Boolean = false,
    content: @Composable androidx.compose.foundation.layout.RowScope.(focused: Boolean) -> Unit,
) {
    var focused by remember { mutableStateOf(false) }
    Row(
        Modifier
            .fillMaxWidth()
            .onFocusChanged { focused = it.isFocused }
            .clip(RoundedCornerShape(12.dp))
            .background(if (focused) TvPalette.Purple.copy(alpha = 0.16f) else Color.Transparent)
            // One click node for every state: a new one loses the focus while a change is saved.
            .clickable(
                role = when {
                    checked != null -> Role.Switch
                    selected != null -> Role.RadioButton
                    else -> Role.Button
                },
                onClick = onClick,
            )
            .semantics {
                checked?.let { toggleableState = ToggleableState(it) }
                selected?.let { this.selected = it }
                if (waiting) disabled()
            }
            .padding(horizontal = 16.dp, vertical = 12.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(16.dp),
    ) {
        content(focused)
    }
}

/** A selectable/greyable choice chip (audio-quality selector). */
@Composable
private fun TvChoicePill(label: String, selected: Boolean, enabled: Boolean, onClick: () -> Unit) {
    var focused by remember { mutableStateOf(false) }
    val scale by animateFloatAsState(if (focused) 1.06f else 1f, label = "choiceScale")
    val bg = when {
        !enabled -> TvPalette.CardIdle.copy(alpha = 0.4f)
        focused -> TvPalette.Purple
        selected -> TvPalette.Purple.copy(alpha = 0.5f)
        else -> TvPalette.CardIdle
    }
    val fg = when {
        !enabled -> TvPalette.TextDim.copy(alpha = 0.5f)
        focused || selected -> Color.White
        else -> TvPalette.TextDim
    }
    Box(
        Modifier
            .scale(scale)
            .onFocusChanged { focused = it.isFocused }
            .clip(RoundedCornerShape(24.dp))
            .background(bg)
            .border(
                BorderStroke(1.dp, if (focused) TvPalette.Purple else Color.White.copy(alpha = 0.12f)),
                RoundedCornerShape(24.dp),
            )
            .selectable(selected, enabled = enabled, role = Role.RadioButton, onClick = onClick)
            .padding(horizontal = 22.dp, vertical = 10.dp),
        contentAlignment = Alignment.Center,
    ) {
        Text(label, color = fg, style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
    }
}
