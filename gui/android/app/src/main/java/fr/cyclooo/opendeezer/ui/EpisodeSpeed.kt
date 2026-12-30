package fr.cyclooo.opendeezer.ui

import androidx.compose.foundation.layout.Box
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Check
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import fr.cyclooo.opendeezer.R
import java.text.NumberFormat

/** The speeds offered for podcast episodes. The engine keeps the one chosen. */
val episodeSpeeds = listOf(0.5, 0.75, 1.0, 1.25, 1.5, 1.75, 2.0)

fun speedText(speed: Double): String = NumberFormat.getInstance().format(speed) + "×"

/** The speed after [speed]: the slowest comes after the fastest. */
fun nextEpisodeSpeed(speed: Double): Double = episodeSpeeds.firstOrNull { it > speed } ?: episodeSpeeds.first()

@Composable
fun EpisodeSpeedButton(speed: Double, onChoose: (Double) -> Unit) {
    var open by remember { mutableStateOf(false) }
    val label = stringResource(R.string.playback_speed)
    Box {
        IconButton(
            onClick = { open = true },
            modifier = Modifier.semantics {
                contentDescription = label
                stateDescription = speedText(speed)
            },
        ) {
            Text(
                speedText(speed),
                color = if (speed == 1.0) MaterialTheme.colorScheme.onSurface else MaterialTheme.colorScheme.primary,
                style = MaterialTheme.typography.labelLarge,
                maxLines = 1,
                softWrap = false,
            )
        }
        DropdownMenu(expanded = open, onDismissRequest = { open = false }) {
            for (choice in episodeSpeeds) {
                DropdownMenuItem(
                    text = { Text(speedText(choice)) },
                    trailingIcon = if (choice == speed) ({ Icon(Icons.Filled.Check, contentDescription = null) }) else null,
                    modifier = Modifier.semantics { selected = choice == speed },
                    onClick = {
                        open = false
                        onChoose(choice)
                    },
                )
            }
        }
    }
}
