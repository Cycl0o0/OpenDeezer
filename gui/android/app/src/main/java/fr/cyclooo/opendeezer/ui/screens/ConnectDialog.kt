package fr.cyclooo.opendeezer.ui.screens

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Cast
import androidx.compose.material.icons.filled.CheckCircle
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.Smartphone
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import fr.cyclooo.opendeezer.R
import fr.cyclooo.opendeezer.engine.ConnectDevice
import fr.cyclooo.opendeezer.engine.Engine
import fr.cyclooo.opendeezer.ui.components.deviceTypeLabel
import kotlinx.coroutines.launch

@Composable
fun ConnectDialog(onDismiss: () -> Unit) {
    val scope = rememberCoroutineScope()
    var devices by remember { mutableStateOf<List<ConnectDevice>?>(null) }
    var connected by remember { mutableStateOf(Engine.connectedDevice()) }
    // Address of the device whose connect failed for lack of pairing; non-null
    // while the code prompt is up.
    var pairingAddr by remember { mutableStateOf<String?>(null) }
    var adding by remember { mutableStateOf(false) }

    var refreshID by remember { mutableStateOf(0) }
    fun refresh() {
        devices = null
        pairingAddr = null
        refreshID++
    }

    // Replacing the effect or dismissing the dialog cancels the Go scan.
    LaunchedEffect(refreshID) {
        devices = Engine.discoverDevices(700L)
        connected = Engine.connectedDevice()
    }

    AlertDialog(
        onDismissRequest = onDismiss,
        confirmButton = { TextButton(onClick = onDismiss) { Text(stringResource(R.string.action_close)) } },
        dismissButton = { TextButton(onClick = { refresh() }) { Text(stringResource(R.string.action_refresh)) } },
        title = { Text(stringResource(R.string.settings_connect)) },
        text = {
            Column {
                // "This device" — selecting it returns playback to local.
                DeviceRow(
                    title = stringResource(R.string.connect_this_device),
                    subtitle = stringResource(R.string.device_self_phone),
                    leading = Icons.Filled.Smartphone,
                    selected = connected.isBlank(),
                    onClick = {
                        scope.launch {
                            Engine.disconnectDevice()
                            connected = ""
                            onDismiss()
                        }
                    },
                )
                Spacer(Modifier.size(4.dp))
                when (val list = devices) {
                    null -> Box(Modifier.fillMaxWidth().padding(16.dp), contentAlignment = Alignment.Center) {
                        CircularProgressIndicator()
                    }
                    else -> if (list.isEmpty()) {
                        Text(
                            stringResource(R.string.connect_no_devices),
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            modifier = Modifier.padding(8.dp),
                        )
                    } else {
                        // Shrinks before what stands below it leaves a small screen.
                        LazyColumn(Modifier.weight(1f, fill = false).heightIn(max = 280.dp)) {
                            items(list, key = { it.addr }) { d ->
                                DeviceRow(
                                    title = d.name.ifBlank { d.addr },
                                    subtitle = if (d.tailnet) stringResource(tailnetState(d)) else listOfNotNull(
                                        deviceTypeLabel(d),
                                        d.version.ifBlank { null }?.let { "v$it" },
                                    ).joinToString(" · "),
                                    leading = Icons.Filled.Cast,
                                    selected = connected == d.addr,
                                    enabled = d.reachable,
                                    onRemove = if (d.tailnet) ({
                                        scope.launch {
                                            Engine.removeTailnetPlayer(d.addr)
                                            devices = devices?.filterNot { it.addr == d.addr }
                                        }
                                    }) else null,
                                    onClick = {
                                        scope.launch {
                                            if (Engine.connectDevice(d.addr)) {
                                                connected = Engine.connectedDevice()
                                                onDismiss()
                                            } else if (Engine.connectNeedsPairing()) {
                                                pairingAddr = d.addr
                                            }
                                        }
                                    },
                                )
                            }
                        }
                        if (list.any { it.tailnet }) {
                            Text(
                                stringResource(R.string.connect_tailnet_note),
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                                modifier = Modifier.padding(vertical = 8.dp),
                            )
                        }
                    }
                }
                TextButton(onClick = { adding = true }) { Text(stringResource(R.string.connect_tailnet_add)) }
            }
        },
    )

    if (adding) {
        AddPlayerDialog(
            onAdded = {
                adding = false
                refresh()
            },
            onDismiss = { adding = false },
        )
    }

    pairingAddr?.let { addr ->
        PairingDialog(
            addr = addr,
            onConnected = {
                pairingAddr = null
                connected = Engine.connectedDevice()
                onDismiss()
            },
            onDismiss = { pairingAddr = null },
        )
    }
}

/** What the picker says under a saved player of the tailnet. */
fun tailnetState(d: ConnectDevice): Int = when {
    !d.reachable -> R.string.connect_tailnet_unreachable
    d.paired -> R.string.connect_tailnet_paired
    else -> R.string.connect_tailnet_needs_code
}

/** What to do for a code on the device at [addr], or what to do again. */
fun pairingText(addr: String, rejected: Boolean): Int = when {
    addr.startsWith("https://") ->
        if (rejected) R.string.connect_tailnet_pairing_failed else R.string.connect_tailnet_pairing_body
    rejected -> R.string.connect_pairing_failed
    else -> R.string.connect_pairing_body
}

/** Asks for the address of a player. One the engine refuses can be corrected. */
@Composable
private fun AddPlayerDialog(onAdded: () -> Unit, onDismiss: () -> Unit) {
    val scope = rememberCoroutineScope()
    var address by remember { mutableStateOf("") }
    var refused by remember { mutableStateOf(false) }

    fun submit() {
        if (address.isBlank()) return
        scope.launch { if (Engine.addTailnetPlayer(address)) onAdded() else refused = true }
    }

    AlertDialog(
        onDismissRequest = onDismiss,
        confirmButton = {
            TextButton(onClick = { submit() }, enabled = address.isNotBlank()) { Text(stringResource(R.string.action_ok)) }
        },
        dismissButton = { TextButton(onClick = onDismiss) { Text(stringResource(R.string.action_close)) } },
        title = { Text(stringResource(R.string.connect_tailnet_add)) },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                Text(stringResource(R.string.connect_tailnet_add_body))
                OutlinedTextField(
                    value = address,
                    onValueChange = {
                        address = it
                        refused = false
                    },
                    label = { Text(stringResource(R.string.connect_tailnet_address)) },
                    placeholder = { Text(TAILNET_ADDRESS_EXAMPLE) },
                    supportingText = if (refused) ({ Text(stringResource(R.string.connect_tailnet_refused)) }) else null,
                    isError = refused,
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth(),
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri, imeAction = ImeAction.Done),
                    keyboardActions = KeyboardActions(onDone = { submit() }),
                )
            }
        },
    )
}

const val TAILNET_ADDRESS_EXAMPLE = "https://desk.example.ts.net:8443"

/** How [pairAndConnect] ended. */
enum class PairingOutcome { CONNECTED, CODE_REJECTED, CONNECT_FAILED }

/**
 * Pairs with the device at [addr] using the code it shows, then connects to it
 * again. The engine only says whether the code was accepted, not why not.
 */
suspend fun pairAndConnect(addr: String, code: String): PairingOutcome = when {
    !Engine.pairDevice(addr, code) -> PairingOutcome.CODE_REJECTED
    Engine.connectDevice(addr) -> PairingOutcome.CONNECTED
    // Paired, yet the device still asks for pairing: have the code typed again.
    Engine.connectNeedsPairing() -> PairingOutcome.CODE_REJECTED
    else -> PairingOutcome.CONNECT_FAILED
}

/**
 * Keeps the digits of a typed pairing code (at most six) as 0-9, whatever
 * digit script the keyboard produced: the device compares plain digits.
 */
fun pairingCodeDigits(input: String): String =
    input.mapNotNull { c -> Character.digit(c, 10).takeIf { it >= 0 } }.take(6).joinToString("")

/**
 * Asks for the 6-digit code the device at [addr] shows, pairs with it and
 * connects again. A refused code leaves the prompt open for another try.
 */
@Composable
private fun PairingDialog(addr: String, onConnected: () -> Unit, onDismiss: () -> Unit) {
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

    AlertDialog(
        onDismissRequest = onDismiss,
        confirmButton = {
            TextButton(onClick = { submit() }, enabled = !busy && code.isNotEmpty()) {
                Text(stringResource(R.string.action_ok))
            }
        },
        dismissButton = { TextButton(onClick = onDismiss) { Text(stringResource(R.string.action_close)) } },
        title = { Text(stringResource(R.string.connect_pairing_title)) },
        text = {
            Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                Text(stringResource(pairingText(addr, false)))
                OutlinedTextField(
                    value = code,
                    onValueChange = { code = pairingCodeDigits(it) },
                    singleLine = true,
                    readOnly = busy,
                    modifier = Modifier.fillMaxWidth(),
                    keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number, imeAction = ImeAction.Done),
                    keyboardActions = KeyboardActions(onDone = { submit() }),
                )
                if (busy) {
                    CircularProgressIndicator(Modifier.size(20.dp), strokeWidth = 2.dp)
                }
                if (rejected) {
                    Text(
                        stringResource(pairingText(addr, true)),
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.error,
                    )
                }
            }
        },
    )
}

@Composable
private fun DeviceRow(
    title: String,
    subtitle: String,
    leading: androidx.compose.ui.graphics.vector.ImageVector,
    selected: Boolean,
    enabled: Boolean = true,
    onRemove: (() -> Unit)? = null,
    onClick: () -> Unit,
) {
    Row(
        Modifier
            .fillMaxWidth()
            .clickable(enabled = enabled, onClick = onClick)
            .padding(vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.Start,
    ) {
        Icon(
            leading,
            contentDescription = null,
            tint = if (selected) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurface,
        )
        Spacer(Modifier.width(12.dp))
        Column(Modifier.weight(1f)) {
            Text(
                title,
                style = MaterialTheme.typography.bodyLarge,
                color = if (enabled) MaterialTheme.colorScheme.onSurface else MaterialTheme.colorScheme.onSurfaceVariant,
            )
            if (subtitle.isNotBlank()) {
                Text(
                    subtitle,
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
        }
        if (selected) {
            Icon(
                Icons.Filled.CheckCircle,
                contentDescription = stringResource(R.string.cd_connected),
                tint = MaterialTheme.colorScheme.primary,
            )
        }
        if (onRemove != null) {
            IconButton(onClick = onRemove) {
                Icon(Icons.Filled.Close, contentDescription = stringResource(R.string.connect_tailnet_remove, title))
            }
        }
    }
}
