package fr.cyclooo.opendeezer.ui.screens

import fr.cyclooo.opendeezer.LocalFileTransfers
import fr.cyclooo.opendeezer.LocalShelf
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.QueueMusic
import androidx.compose.material.icons.filled.Favorite
import androidx.compose.material.icons.filled.Download
import androidx.compose.material.icons.filled.DownloadForOffline
import androidx.compose.material.icons.filled.History
import androidx.compose.material.icons.filled.Podcasts
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.ListItem
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.res.stringResource
import fr.cyclooo.opendeezer.R
import fr.cyclooo.opendeezer.Routes

/**
 * Liked songs, downloads, lists saved for offline play, saved albums, artists and
 * playlists, podcasts and history. The bar's Library tab.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun LibraryScreen(onNavigate: (String) -> Unit) {
    val shelf = LocalShelf.current
    val exports = LocalFileTransfers.current
    Scaffold(
        topBar = {
            TopAppBar(title = { Text(stringResource(R.string.nav_library)) })
        },
    ) { padding ->
        LazyColumn(Modifier.fillMaxSize().padding(padding)) {
            item {
                LibraryDestination(Icons.Filled.Favorite, R.string.home_liked) {
                    onNavigate(Routes.LIKED)
                }
            }
            if (exports != null) item {
                LibraryDestination(Icons.Filled.Download, R.string.settings_downloads) { exports.open() }
            }
            if (shelf != null) item {
                LibraryDestination(Icons.Filled.DownloadForOffline, R.string.shelf_title) { shelf.show(null) }
            }
            item {
                // One page has all three.
                LibraryDestination(
                    Icons.AutoMirrored.Filled.QueueMusic,
                    R.string.section_albums, R.string.section_artists, R.string.section_playlists,
                ) {
                    onNavigate(Routes.PLAYLISTS)
                }
            }
            item {
                LibraryDestination(Icons.Filled.Podcasts, R.string.podcasts_title) {
                    onNavigate(Routes.PODCASTS)
                }
            }
            item {
                LibraryDestination(Icons.Filled.History, R.string.history_title) {
                    onNavigate(Routes.HISTORY)
                }
            }
        }
    }
}

@Composable
private fun LibraryDestination(icon: ImageVector, vararg labels: Int, onClick: () -> Unit) {
    ListItem(
        headlineContent = { Text(labels.map { stringResource(it) }.joinToString(" · ")) },
        leadingContent = {
            Icon(icon, contentDescription = null, tint = MaterialTheme.colorScheme.primary)
        },
        modifier = Modifier.clickable(onClick = onClick),
    )
}
