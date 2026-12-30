// The control API and the MCP tools, as listed on the developers page.
// Sources: routes() and the handlers in internal/control/control.go, and
// cmd/opendeezer-mcp/tools.go. In the texts, `backticks` mark code.

export type Endpoint = { method: 'GET' | 'POST'; paths: string[]; action: string };

export const endpointGroups: { name: string; endpoints: Endpoint[] }[] = [
  {
    name: 'State',
    endpoints: [
      { method: 'GET', paths: ['/whoami'], action: 'Account name and plan, how to authenticate, and `commands`: what this player supports. Needs no credentials.' },
      { method: 'GET', paths: ['/status'], action: 'Playback snapshot: state, track, position, volume, repeat, shuffle, queue and sleep timer.' },
      { method: 'GET', paths: ['/events'], action: 'Server-sent events: `state` carries the snapshot each time it changes, `finished` the id of a track that ended by itself.' },
    ],
  },
  {
    name: 'Browse',
    endpoints: [
      { method: 'GET', paths: ['/playlists'], action: 'The playlists of the account.' },
      { method: 'GET', paths: ['/search?q='], action: 'Tracks, albums, artists and playlists.' },
      { method: 'GET', paths: ['/history/recent?n='], action: 'What this player played last, newest first: 50 entries, or `n` up to 500.' },
    ],
  },
  {
    name: 'Transport',
    endpoints: [
      { method: 'POST', paths: ['/playpause', '/next', '/prev', '/stop', '/restart'], action: '`/restart` goes back to the start of the track.' },
      { method: 'POST', paths: ['/seek?ms='], action: 'Position in milliseconds.' },
      { method: 'POST', paths: ['/volume?v='], action: 'From 0 to 1.' },
      { method: 'POST', paths: ['/repeat?mode='], action: '`off`, `all` or `one`. Without `mode`, the next of the three.' },
      { method: 'POST', paths: ['/shuffle?on='], action: '`true` or `false`. Without `on`, the opposite of now.' },
    ],
  },
  {
    name: 'Play',
    endpoints: [
      { method: 'POST', paths: ['/play/track?id=', '/play/playlist?id=', '/play/album?id='], action: 'Replaces the queue and plays from the first track.' },
      { method: 'POST', paths: ['/play/mix/track?id=', '/play/mix/artist?id='], action: 'The same with a Deezer mix based on a track or an artist.' },
    ],
  },
  {
    name: 'Queue',
    endpoints: [
      { method: 'POST', paths: ['/queue/add?id=&next='], action: '`next=1` puts the track after the current one, `next=0` at the end.' },
      { method: 'POST', paths: ['/queue/jump?i=', '/queue/remove?i='], action: 'Plays or removes the entry at `i`. Positions count from 0.' },
      { method: 'POST', paths: ['/queue/move?from=&to='], action: 'Moves an entry.' },
      { method: 'POST', paths: ['/queue/set'], action: 'Replaces the queue without starting it. JSON body: `{"tracks":[{"id":"3135556"}],"index":0}`. The terminal client does not have it.' },
    ],
  },
  {
    name: 'Sleep timer and equalizer',
    endpoints: [
      { method: 'POST', paths: ['/sleep?minutes=', '/sleep?eot=1', '/sleep?cancel=1'], action: 'Pauses after 1 to 1440 minutes, or at the end of the track; `cancel` turns the timer off.' },
      { method: 'GET', paths: ['/eq'], action: 'Equalizer state, band frequencies and preset names.' },
      { method: 'POST', paths: ['/eq'], action: 'One or more of `on`, `mono`, `preset`, `preamp`, and `band` (from 0) with `db`. Answers with the new equalizer state.' },
    ],
  },
  {
    name: 'Phone remote',
    endpoints: [
      { method: 'GET', paths: ['/remote'], action: 'The phone remote’s page, while it is turned on.' },
      { method: 'POST', paths: ['/pair'], action: 'Exchanges the 6-digit code for a session. See “Pair with a code”.' },
    ],
  },
];

export const answers = [
  { code: '200', meaning: 'Done or accepted. Commands answer with the `/status` snapshot, taken at once: it may not show the change yet.' },
  { code: '400', meaning: 'A parameter is missing or not valid.' },
  { code: '401', meaning: 'Wrong or missing credentials, or a session that has ended.' },
  { code: '403', meaning: 'The request comes from a web page, or uses a host name the player does not know. Use its IP address or `localhost`.' },
  { code: '404', meaning: 'Not here: an unknown path, `/remote` while the phone remote is off, or `/pair` when no code is waiting.' },
  { code: '405', meaning: '`GET` where `POST` is needed, or the reverse.' },
  { code: '409', meaning: 'Understood, but not possible: the track can’t be played, the list is empty, the queue has no such position.' },
  { code: '413', meaning: 'A `/queue/set` body over 8 MB.' },
  { code: '429', meaning: 'Too many wrong pairing codes. After five, an address waits 15 minutes.' },
  { code: '501', meaning: 'This player does not have the command. `/whoami` lists the ones it has.' },
  { code: '502', meaning: 'Deezer refused the request or could not be reached. Also the answer to an unknown equalizer preset or band.' },
  { code: '503', meaning: 'More than 32 event streams are open, more than 32 commands are running, or the player is not ready to browse.' },
];

export const mcpTools = [
  { group: 'Playback', tools: ['get_status', 'play_pause', 'next', 'prev', 'stop', 'restart', 'seek', 'set_volume', 'cycle_repeat', 'set_repeat', 'toggle_shuffle', 'set_shuffle'] },
  { group: 'Play', tools: ['play_track', 'play_album', 'play_playlist', 'play_mix_track', 'play_mix_artist'] },
  { group: 'Queue', tools: ['queue_add', 'queue_jump', 'queue_remove', 'queue_move'] },
  { group: 'Browse', tools: ['search', 'list_playlists', 'history_recent'] },
  { group: 'Sleep timer', tools: ['set_sleep_timer', 'cancel_sleep_timer'] },
  { group: 'Equalizer', tools: ['get_eq', 'set_eq'] },
  { group: 'Devices', tools: ['whoami', 'list_devices', 'select_device'] },
];
