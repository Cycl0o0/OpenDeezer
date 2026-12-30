package fr.cyclooo.opendeezer.ui.screens

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ArrowBack
import androidx.compose.material.icons.filled.Clear
import androidx.compose.material.icons.filled.History
import androidx.compose.material.icons.filled.Search
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.SavedStateHandle
import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import fr.cyclooo.opendeezer.R
import fr.cyclooo.opendeezer.engine.Album
import fr.cyclooo.opendeezer.engine.ArtistInfo
import fr.cyclooo.opendeezer.engine.Engine
import fr.cyclooo.opendeezer.engine.Playlist
import fr.cyclooo.opendeezer.engine.Podcast
import fr.cyclooo.opendeezer.engine.SearchResults
import fr.cyclooo.opendeezer.player.PlayerController
import fr.cyclooo.opendeezer.ui.components.CenteredMessage
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/** The search page of [listener]: its text, its results and the searches made before. */
internal class SearchModel(private val saved: SavedStateHandle, private val listener: String) : ViewModel() {
    var query by mutableStateOf(saved.get<String>("query").orEmpty())
        private set
    var results by mutableStateOf(SearchResults.EMPTY)
        private set
    /** What [results] are for; "" after an error. */
    var searched by mutableStateOf("")
        private set
    var searching by mutableStateOf(false)
        private set
    var failed by mutableStateOf(false)
        private set
    var recent by mutableStateOf<List<String>>(emptyList())
        private set

    private var job: Job? = null
    /** The search that waits for its answer. */
    private var asked = ""

    init {
        updateRecent {}
        search(query.trim())
    }

    /** Searches once the keys have rested, so that a word is not one search per letter. */
    fun type(text: String) {
        query = text
        saved["query"] = text
        search(text.trim(), after = 300)
    }

    /** Searches at once, and keeps the search. */
    fun submit(text: String = query) {
        type(text)
        if (text.isBlank()) return
        search(text.trim())
        updateRecent { Engine.addRecentSearch(listener, text.trim()) }
    }

    private fun search(text: String, after: Long = 0) {
        if (text.isNotEmpty() && text == asked) return
        job?.cancel() // with it goes an answer to older text
        asked = ""
        failed = false
        if (Engine.looksLikeLink(text)) { // the search key opens it; the results stay
            searching = false
            return
        }
        searching = text.isNotEmpty() && text != searched
        if (text.isEmpty()) {
            results = SearchResults.EMPTY
            searched = ""
        }
        if (!searching) return
        job = viewModelScope.launch {
            delay(after)
            asked = text
            val found = Engine.searchOrNull(text)
            asked = ""
            failed = found == null
            results = found ?: SearchResults.EMPTY
            searched = if (found == null) "" else text
            searching = false
        }
    }

    /** A result was opened: this search is worth finding again. */
    fun keep() = searched.let { text -> if (text.isNotEmpty()) updateRecent { Engine.addRecentSearch(listener, text) } }

    fun clearRecent() = updateRecent { Engine.clearRecentSearches(listener) }

    private fun updateRecent(change: suspend () -> Unit) {
        viewModelScope.launch {
            change()
            recent = Engine.recentSearches(listener)
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun SearchScreen(
    model: SearchModel,
    player: PlayerController,
    onBack: () -> Unit,
    onAlbum: (Album) -> Unit,
    onArtist: (ArtistInfo) -> Unit,
    onPlaylist: (Playlist) -> Unit,
    onPodcast: (Podcast) -> Unit,
    onSeeAll: (type: String, query: String) -> Unit,
    onLink: suspend (Engine.ResolvedLink) -> Boolean,
) {
    val results = model.results
    val scope = rememberCoroutineScope() // leaving the page drops a link that is still opening
    var opening by remember { mutableStateOf<Job?>(null) }
    var linkFailed by rememberSaveable { mutableStateOf(false) }
    val isLink = remember(model.query) { Engine.looksLikeLink(model.query) }
    fun type(text: String) {
        if (text == model.query) return // the keyboard can repeat the text after its search key
        opening?.cancel()
        opening = null
        linkFailed = false
        model.type(text)
    }
    fun openLink() {
        opening?.cancel()
        linkFailed = false
        opening = scope.launch {
            val link = Engine.resolveLink(model.query.trim())
            linkFailed = link == null || !onLink(link)
            opening = null
        }
    }
    val focusRequester = remember { FocusRequester() }
    val focusManager = LocalFocusManager.current
    val keyboardController = LocalSoftwareKeyboardController.current
    val listState = rememberLazyListState()

    // Not on the way back from a result: the keyboard would cover the others.
    LaunchedEffect(Unit) {
        if (model.query.isEmpty()) {
            focusRequester.requestFocus()
            keyboardController?.show()
        }
    }
    // Other results begin at their top.
    var shown by rememberSaveable { mutableStateOf(model.searched) }
    LaunchedEffect(model.searched) {
        if (model.searched.isNotEmpty() && model.searched != shown) listState.scrollToItem(0)
        if (model.searched.isNotEmpty()) shown = model.searched
    }

    Scaffold(
        topBar = {
            TopAppBar(
                title = { Text(stringResource(R.string.search_title)) },
                navigationIcon = {
                    IconButton(onClick = onBack) {
                        Icon(Icons.AutoMirrored.Filled.ArrowBack, contentDescription = stringResource(R.string.action_back))
                    }
                },
            )
        },
    ) { padding ->
        Column(Modifier.fillMaxSize().padding(padding)) {
            OutlinedTextField(
                value = model.query,
                onValueChange = ::type,
                placeholder = { Text(stringResource(R.string.search_hint)) },
                leadingIcon = {
                    if (model.searching || opening != null) {
                        CircularProgressIndicator(Modifier.size(20.dp), strokeWidth = 2.dp)
                    } else {
                        Icon(Icons.Filled.Search, contentDescription = null)
                    }
                },
                trailingIcon = if (model.query.isNotEmpty()) {
                    {
                        IconButton(onClick = { type("") }) {
                            Icon(
                                Icons.Filled.Clear,
                                contentDescription = stringResource(R.string.action_clear),
                            )
                        }
                    }
                } else null,
                supportingText = if (linkFailed) {
                    { Text(stringResource(R.string.link_open_failed)) }
                } else null,
                isError = linkFailed,
                singleLine = true,
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 16.dp, vertical = 8.dp)
                    .focusRequester(focusRequester),
                keyboardOptions = KeyboardOptions(imeAction = ImeAction.Search),
                keyboardActions = KeyboardActions(
                    onSearch = {
                        if (isLink) openLink() else model.submit()
                        focusManager.clearFocus()
                        keyboardController?.hide()
                    },
                ),
            )
            Box(Modifier.fillMaxSize()) {
                val hasResults = !results.isEmpty || results.podcasts.isNotEmpty()
                when {
                    model.query.isBlank() -> if (model.recent.isEmpty()) {
                        CenteredMessage(stringResource(R.string.search_empty_prompt))
                    } else {
                        RecentSearches(
                            model.recent,
                            onSearch = {
                                focusManager.clearFocus()
                                model.submit(it)
                            },
                            onClear = model::clearRecent,
                        )
                    }
                    model.failed -> Column(
                        Modifier.fillMaxSize(),
                        verticalArrangement = Arrangement.Center,
                        horizontalAlignment = Alignment.CenterHorizontally,
                    ) {
                        Text(
                            stringResource(R.string.tv_load_error),
                            modifier = Modifier.padding(horizontal = 32.dp),
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            textAlign = TextAlign.Center,
                        )
                        TextButton(onClick = model::submit) {
                            Text(stringResource(R.string.action_retry))
                        }
                    }
                    // Older results stay until the new ones are there.
                    hasResults -> SearchResultsList(
                        results = results,
                        player = player,
                        onAlbum = { model.keep(); onAlbum(it) },
                        onArtist = { model.keep(); onArtist(it) },
                        onPlaylist = { model.keep(); onPlaylist(it) },
                        modifier = Modifier.fillMaxSize(),
                        onTrack = { model.keep(); player.playQueue(results.tracks, it) },
                        onPodcast = { model.keep(); onPodcast(it) },
                        onSeeAll = { model.keep(); onSeeAll(it, model.searched) },
                        state = listState,
                    )
                    !model.searching && !isLink -> CenteredMessage(stringResource(R.string.search_no_results))
                }
            }
        }
    }
}

@Composable
private fun RecentSearches(searches: List<String>, onSearch: (String) -> Unit, onClear: () -> Unit) {
    LazyColumn(Modifier.fillMaxSize()) {
        item {
            ResultsHeader(stringResource(R.string.search_recent), onClear, stringResource(R.string.action_clear))
        }
        items(searches) { text ->
            Row(
                Modifier
                    .fillMaxWidth()
                    .clickable { onSearch(text) }
                    .heightIn(min = 48.dp)
                    .padding(horizontal = 16.dp, vertical = 8.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(16.dp),
            ) {
                Icon(Icons.Filled.History, contentDescription = null, tint = MaterialTheme.colorScheme.onSurfaceVariant)
                Text(text, style = MaterialTheme.typography.bodyLarge, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
        }
    }
}
