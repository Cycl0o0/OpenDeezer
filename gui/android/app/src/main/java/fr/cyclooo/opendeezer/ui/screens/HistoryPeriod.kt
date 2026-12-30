package fr.cyclooo.opendeezer.ui.screens

import android.net.Uri
import android.widget.Toast
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts.CreateDocument
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.SaveAlt
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.FilterChip
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import fr.cyclooo.opendeezer.LocalLibrary
import fr.cyclooo.opendeezer.R
import fr.cyclooo.opendeezer.engine.Engine
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/** The period of the listening stats, in days; 0 = everything. */
@Composable
internal fun HistoryPeriodChips(days: Int, onDays: (Int) -> Unit) {
    Row(
        Modifier.horizontalScroll(rememberScrollState()).padding(horizontal = 16.dp).selectableGroup(),
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        for ((value, label) in listOf(
            7 to R.string.history_last_7_days,
            30 to R.string.history_stats_section,
            0 to R.string.history_all_time,
        )) {
            FilterChip(selected = days == value, onClick = { onDays(value) }, label = { Text(stringResource(label)) })
        }
    }
}

/** Saves the plays of the chosen period to a file the user picks. */
@Composable
internal fun HistoryExportAction(days: Int) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val listener = LocalLibrary.current.listener
    var open by remember { mutableStateOf(false) }
    val done = stringResource(R.string.history_exported)
    val failed = stringResource(R.string.history_export_failed)

    fun save(format: String, uri: Uri?) {
        if (uri == null) return
        scope.launch {
            val saved = withContext(Dispatchers.IO) {
                runCatching {
                    val text = Engine.historyExport(listener, format, days)
                    check(text.isNotEmpty())
                    context.contentResolver.openOutputStream(uri, "wt")!!.use { it.write(text.toByteArray()) }
                }.isSuccess
            }
            Toast.makeText(context, if (saved) done else failed, Toast.LENGTH_LONG).show()
        }
    }

    val csv = rememberLauncherForActivityResult(CreateDocument("text/csv")) { save("csv", it) }
    val json = rememberLauncherForActivityResult(CreateDocument("application/json")) { save("json", it) }
    val name = "opendeezer-history-" + SimpleDateFormat("yyyy-MM-dd", Locale.US).format(Date())

    Box {
        IconButton(onClick = { open = true }) {
            Icon(Icons.Filled.SaveAlt, contentDescription = stringResource(R.string.history_export))
        }
        DropdownMenu(expanded = open, onDismissRequest = { open = false }) {
            DropdownMenuItem(
                text = { Text(stringResource(R.string.history_export_as, "CSV")) },
                onClick = { open = false; csv.launch("$name.csv") },
            )
            DropdownMenuItem(
                text = { Text(stringResource(R.string.history_export_as, "JSON")) },
                onClick = { open = false; json.launch("$name.json") },
            )
        }
    }
}
