package fr.cyclooo.opendeezer

import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.RadioButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.key
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.unit.dp
import fr.cyclooo.opendeezer.PlaylistAddition.Phase as AddPhase
import fr.cyclooo.opendeezer.PlaylistForm.Phase
import fr.cyclooo.opendeezer.engine.Engine
import kotlinx.coroutines.launch

@Composable
fun PlaylistFormDialog(form: PlaylistForm, dismiss: () -> Unit) = key(form) { FormDialog(form, dismiss) }

// Its own function: a return out of key() compiles to a call the APK packager rejects.
@Composable
private fun FormDialog(form: PlaylistForm, dismiss: () -> Unit) {
    val library = LocalLibrary.current
    val scope = rememberCoroutineScope()
    val phase = form.phase
    val writing = phase == Phase.Saving
    LaunchedEffect(form) { form.load(Engine::playlistForm) }
    if (phase == Phase.Closed || form.listener != library.listener) {
        LaunchedEffect(form) { dismiss() }
        return
    }

    AlertDialog(
        onDismissRequest = { if (!writing) dismiss() },
        title = { Text(stringResource(if (form.creating) R.string.playlist_new else R.string.playlist_edit)) },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState())) {
                when (phase) {
                    Phase.Initial, Phase.Loading -> LinearProgressIndicator(Modifier.fillMaxWidth())
                    Phase.Unavailable -> Text(stringResource(R.string.tv_load_error))
                    Phase.ReadOnly -> Text(stringResource(R.string.playlist_readonly))
                    Phase.Unconfirmed -> Text(stringResource(R.string.playlist_unconfirmed))
                    else -> {
                        if (phase == Phase.Invalid) Text(stringResource(R.string.library_change_failed))
                        if (phase == Phase.Changed) Text(stringResource(R.string.playlist_changed))
                        if (writing) LinearProgressIndicator(Modifier.fillMaxWidth())
                        PlaylistFields(form, enabled = form.editable)
                    }
                }
            }
        },
        confirmButton = {
            when (phase) {
                Phase.Ready, Phase.Invalid, Phase.Saving -> TextButton(
                    enabled = form.canSave,
                    onClick = { scope.launch { form.save(Engine::playlistForm, library::playlistChanged) } },
                ) { Text(stringResource(if (form.creating) R.string.playlist_create else R.string.library_save)) }
                Phase.Changed, Phase.Unavailable -> TextButton(
                    onClick = { scope.launch { form.load(Engine::playlistForm) } },
                ) { Text(stringResource(if (phase == Phase.Changed) R.string.playlist_reload else R.string.action_retry)) }
                else -> Unit
            }
        },
        dismissButton = {
            TextButton(onClick = dismiss, enabled = !writing) { Text(stringResource(R.string.action_close)) }
        },
    )
}

@Composable
internal fun PlaylistFields(form: PlaylistForm, enabled: Boolean) {
    OutlinedTextField(
        value = form.title, onValueChange = { form.title = it },
        label = { Text(stringResource(R.string.playlist_name)) },
        singleLine = true, enabled = enabled, modifier = Modifier.fillMaxWidth(),
    )
    OutlinedTextField(
        value = form.description, onValueChange = { form.description = it },
        label = { Text(stringResource(R.string.playlist_description)) },
        minLines = 2, maxLines = 4, enabled = enabled, modifier = Modifier.fillMaxWidth(),
    )
    Column(Modifier.selectableGroup().padding(top = 8.dp)) {
        for ((mode, label) in listOf(
            "private" to R.string.playlist_private,
            "public" to R.string.playlist_public,
            "collaborative" to R.string.playlist_collaborative,
        )) {
            val selected = form.visibility == mode
            Row(
                Modifier.fillMaxWidth().selectable(selected, enabled = enabled, role = Role.RadioButton) {
                    form.visibility = mode
                }.padding(vertical = 12.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                RadioButton(selected, onClick = null, enabled = enabled)
                Text(stringResource(label), Modifier.padding(start = 12.dp))
            }
        }
    }
}

@Composable
fun PlaylistAdditionDialog(picker: PlaylistAddition, dismiss: () -> Unit) = key(picker) { AdditionDialog(picker, dismiss) }

@Composable
private fun AdditionDialog(picker: PlaylistAddition, dismiss: () -> Unit) {
    val library = LocalLibrary.current
    val scope = rememberCoroutineScope()
    val phase = picker.phase
    if (phase == AddPhase.Closed || picker.listener != library.listener) {
        LaunchedEffect(picker) { dismiss() }
        return
    }
    fun submit(id: String? = null) {
        scope.launch { picker.submit(phase, id, Engine::playlistForm, library::playlistChanged) }
    }
    AlertDialog(
        onDismissRequest = dismiss,
        title = { Text(stringResource(when (phase) {
            AddPhase.Draft -> R.string.playlist_new
            AddPhase.Review -> R.string.playlist_repeat_title
            else -> R.string.playlist_add
        })) },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState())) {
                when (phase) {
                    AddPhase.Picking -> {
                        TextButton(onClick = picker::newPlaylist) { Text(stringResource(R.string.playlist_new)) }
                        if (library.loading) {
                            LinearProgressIndicator(Modifier.fillMaxWidth())
                        } else {
                            if (library.rows?.playlists == null) {
                                TextButton(onClick = { library.load(retry = true) }) { Text(stringResource(R.string.action_retry)) }
                            }
                            library.rows?.playlists?.filter { it.canEdit }?.forEach { list ->
                                TextButton(onClick = { submit(list.id) }, modifier = Modifier.fillMaxWidth()) {
                                    Text(list.name + " · " + list.owner)
                                }
                            }
                        }
                    }
                    AddPhase.Draft -> PlaylistFields(picker.draft, enabled = true)
                    AddPhase.Saving -> LinearProgressIndicator(Modifier.fillMaxWidth())
                    AddPhase.Review -> Text(stringResource(R.string.playlist_repeats, picker.repeats))
                    AddPhase.Added -> Text(stringResource(R.string.playlist_added))
                    AddPhase.Partial -> Text(stringResource(R.string.playlist_partial))
                    AddPhase.Changed -> Text(stringResource(R.string.playlist_selection_changed))
                    AddPhase.Failed -> Text(stringResource(R.string.playlist_unconfirmed))
                    AddPhase.Closed -> Unit
                }
            }
        },
        confirmButton = {
            when (phase) {
                AddPhase.Draft -> TextButton(enabled = picker.draft.canSave, onClick = { submit() }) {
                    Text(stringResource(R.string.playlist_create))
                }
                AddPhase.Review -> TextButton(onClick = { submit() }) { Text(stringResource(R.string.playlist_keep)) }
                else -> Unit
            }
        },
        dismissButton = {
            TextButton(onClick = dismiss, enabled = phase != AddPhase.Saving) { Text(stringResource(R.string.action_close)) }
        },
    )
}
