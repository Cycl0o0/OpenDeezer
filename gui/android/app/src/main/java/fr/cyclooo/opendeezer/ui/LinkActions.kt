package fr.cyclooo.opendeezer.ui

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.widget.Toast
import androidx.compose.foundation.layout.Box
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.ContentCopy
import androidx.compose.material.icons.filled.MoreVert
import androidx.compose.material.icons.filled.Share
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import fr.cyclooo.opendeezer.R
import fr.cyclooo.opendeezer.engine.Engine

/** Puts the public Deezer page on the clipboard and says so. */
fun copyDeezerLink(context: Context, kind: String, id: String) {
    val url = Engine.shareURL(kind, id)
    if (url.isBlank()) return
    val clipboard = context.getSystemService(ClipboardManager::class.java) ?: return
    clipboard.setPrimaryClip(ClipData.newPlainText("link", url))
    Toast.makeText(context, context.getString(R.string.link_copied), Toast.LENGTH_SHORT).show()
}

/** Opens the system share sheet with the public Deezer page. */
fun shareDeezerLink(context: Context, kind: String, id: String) {
    val url = Engine.shareURL(kind, id)
    if (url.isBlank()) return
    val send = Intent(Intent.ACTION_SEND).apply {
        type = "text/plain"
        putExtra(Intent.EXTRA_TEXT, url)
    }
    context.startActivity(Intent.createChooser(send, null))
}

/** Copy and Share for a menu that already names one Deezer item. */
@Composable
fun DeezerLinkMenuItems(kind: String, id: String, onDismiss: () -> Unit) {
    val context = LocalContext.current
    if (kind.isBlank() || id.isBlank()) return
    DropdownMenuItem(
        text = { Text(stringResource(R.string.action_copy_link)) },
        leadingIcon = { Icon(Icons.Filled.ContentCopy, contentDescription = null) },
        onClick = {
            onDismiss()
            copyDeezerLink(context, kind, id)
        },
    )
    DropdownMenuItem(
        text = { Text(stringResource(R.string.action_share)) },
        leadingIcon = { Icon(Icons.Filled.Share, contentDescription = null) },
        onClick = {
            onDismiss()
            shareDeezerLink(context, kind, id)
        },
    )
}

/** More button whose menu is Copy and Share, and [more] below them. */
@Composable
fun DeezerLinkMenuButton(kind: String, id: String, more: @Composable (dismiss: () -> Unit) -> Unit = {}) {
    var open by remember(kind, id) { mutableStateOf(false) }
    if (kind.isBlank() || id.isBlank()) return
    Box {
        IconButton(onClick = { open = true }) {
            Icon(Icons.Filled.MoreVert, contentDescription = stringResource(R.string.cd_more))
        }
        DropdownMenu(expanded = open, onDismissRequest = { open = false }) {
            DeezerLinkMenuItems(kind, id) { open = false }
            more { open = false }
        }
    }
}
