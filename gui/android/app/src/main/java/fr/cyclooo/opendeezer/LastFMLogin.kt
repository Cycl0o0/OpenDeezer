package fr.cyclooo.opendeezer

import android.content.Intent
import android.net.Uri
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.DialogProperties
import androidx.compose.ui.window.SecureFlagPolicy
import fr.cyclooo.opendeezer.engine.Engine
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch

internal class LastFMLogin(
    private val scope: CoroutineScope,
    private val owner: String,
    private val valid: () -> Boolean,
) {
    var setting by mutableIntStateOf(Engine.listening(1))
        private set
    var account by mutableStateOf(Engine.lastFMName(owner))
        private set
    var disconnecting by mutableStateOf(false)
        private set
    var open by mutableStateOf(false)
        private set
    var busy by mutableStateOf(false)
        private set
    var page by mutableStateOf("")
        private set
    var message by mutableIntStateOf(0)
        private set
    private var handle = ""

    fun show() {
        if (scope.isActive && valid() && !open) {
            disconnecting = account.isNotEmpty()
            open = true
            message = 0
        }
    }

    fun close() {
        val old = handle
        handle = ""
        page = ""
        open = false
        disconnecting = false
        busy = false
        message = 0
        if (old.isNotEmpty()) {
            Engine.cancelLastFM(old)
            // Dismissal can arrive after the write but before its callback.
            if (scope.isActive && valid()) refresh()
        }
    }

    fun disconnect(displayed: String) {
        if (!open || !disconnecting || busy || displayed != account || !scope.isActive || !valid()) return
        val id = Engine.newLastFMDisconnect(owner)
        if (id.isEmpty()) {
            message = R.string.share_failed
            return
        }
        handle = id
        busy = true
        scope.launch {
            val result = Engine.disconnectLastFM(id, displayed)
            if (!current(id) || !disconnecting) return@launch
            close()
            if (!result) {
                if (account.isNotEmpty()) {
                    open = true
                    disconnecting = true
                    message = R.string.share_failed
                }
            }
        }
    }

    private fun refresh() {
        setting = Engine.listening(1)
        account = Engine.lastFMName(owner)
    }

    fun toggle(on: Boolean): Boolean {
        if (!scope.isActive || !valid() || open) return false
        val changed = Engine.setListening(1, on)
        setting = Engine.listening(1)
        return changed
    }

    private fun current(id: String) = scope.isActive && open && handle == id && valid()

    fun request(key: String, secret: String) {
        if (!open || disconnecting || busy || handle.isNotEmpty() || !scope.isActive || !valid()) return
        val id = Engine.newLastFMApproval(owner)
        if (id.isEmpty()) {
            message = R.string.fm_failed
            return
        }
        handle = id
        busy = true
        message = 0
        scope.launch {
            val url = Engine.lastFMURL(id, key, secret)
            if (!current(id)) return@launch
            busy = false
            if (url.isEmpty()) {
                close()
                open = true
                message = R.string.fm_failed
            } else {
                page = url
            }
        }
    }

    fun confirm() {
        val id = handle
        if (busy || id.isEmpty() || page.isEmpty() || !current(id)) return
        busy = true
        message = 0
        scope.launch {
            val status = Engine.finishLastFM(id)
            if (!current(id)) return@launch
            busy = false
            when (status) {
                1 -> {
                    close()
                }
                0 -> message = R.string.fm_waiting
                -4 -> message = R.string.fm_retry_save
                else -> {
                    close()
                    open = true
                    message = if (status == -3) R.string.fm_conflict else R.string.fm_failed
                }
            }
        }
    }
}

@Composable
internal fun rememberLastFMLogin(vm: AppViewModel): LastFMLogin {
    val scope = rememberCoroutineScope()
    val epoch = vm.listenerEpoch
    val ready = vm.stage == AuthStage.READY && !vm.busy
    val login = remember(vm, epoch, ready) {
        val owner = if (ready) Engine.libraryListener() else ""
        LastFMLogin(scope, owner) {
            owner.isNotBlank() && vm.listenerEpoch == epoch && vm.stage == AuthStage.READY &&
                !vm.busy && Engine.libraryListener() == owner
        }
    }
    DisposableEffect(login) { onDispose { login.close() } }
    return login
}

// The browser may pause the activity. Keep the attempt until dismissal, but
// never restore a secret or a browser URL from saved instance state.
@Composable
internal fun LastFMDialog(login: LastFMLogin) {
    if (!login.open) return
    val context = LocalContext.current
    var key by remember(login) { mutableStateOf("") }
    var secret by remember(login) { mutableStateOf("") }
    var visited by remember(login) { mutableStateOf(false) }
    var browserFailed by remember(login) { mutableStateOf(false) }
    fun browser(url: String) {
        val uri = Uri.parse(url)
        browserFailed = runCatching {
            require(uri.scheme == "https" && uri.host == "www.last.fm" && uri.port == -1 && uri.userInfo == null)
            context.startActivity(Intent(Intent.ACTION_VIEW, uri).addCategory(Intent.CATEGORY_BROWSABLE))
        }.isFailure
    }
    AlertDialog(
        onDismissRequest = login::close,
        properties = DialogProperties(securePolicy = SecureFlagPolicy.SecureOn),
        title = { Text(stringResource(if (login.disconnecting) R.string.fm_disconnect else R.string.fm_connect)) },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                if (login.disconnecting) {
                    Text(stringResource(R.string.fm_erase, login.account))
                } else if (login.page.isEmpty() && !login.busy) {
                    Text(stringResource(R.string.fm_own))
                    TextButton(onClick = { browser("https://www.last.fm/api/account/create") }) {
                        Text(stringResource(R.string.fm_create))
                    }
                    OutlinedTextField(
                        value = key, onValueChange = { key = it }, singleLine = true,
                        label = { Text(stringResource(R.string.fm_key)) },
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Ascii, autoCorrectEnabled = false),
                        modifier = Modifier.fillMaxWidth(),
                    )
                    OutlinedTextField(
                        value = secret, onValueChange = { secret = it }, singleLine = true,
                        label = { Text(stringResource(R.string.fm_secret)) },
                        visualTransformation = PasswordVisualTransformation(),
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password),
                        modifier = Modifier.fillMaxWidth(),
                    )
                } else if (login.busy) {
                    Text(stringResource(R.string.fm_working))
                } else {
                    Text(stringResource(R.string.fm_instructions))
                    if (visited && login.message != R.string.fm_retry_save) {
                        TextButton(onClick = { browser(login.page) }) { Text(stringResource(R.string.fm_browser)) }
                    }
                }
                if (browserFailed) Text(stringResource(R.string.fm_no_browser), color = MaterialTheme.colorScheme.error)
                if (login.message != 0) Text(stringResource(login.message), color = MaterialTheme.colorScheme.error)
            }
        },
        confirmButton = {
            val credentials = login.page.isEmpty() && !login.disconnecting
            val displayed = login.account
            TextButton(
                enabled = !login.busy && (!credentials || (key.isNotBlank() && secret.isNotBlank())),
                onClick = {
                    if (login.disconnecting) {
                        login.disconnect(displayed)
                    } else if (credentials) {
                        visited = false
                        browserFailed = false
                        login.request(key, secret)
                        key = ""
                        secret = ""
                    } else if (!visited) {
                        browser(login.page)
                        visited = !browserFailed
                    } else {
                        login.confirm()
                    }
                },
            ) {
                Text(stringResource(when {
                    login.disconnecting -> R.string.fm_disconnect
                    credentials -> R.string.fm_request
                    login.message == R.string.fm_retry_save -> R.string.action_retry
                    !visited -> R.string.fm_browser
                    else -> R.string.fm_confirm
                }))
            }
        },
        dismissButton = { TextButton(onClick = login::close) { Text(stringResource(R.string.action_cancel)) } },
    )
}
