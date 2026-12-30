package ui

import (
	"github.com/Cycl0o0/OpenDeezer/v4/internal/audio"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/config"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/discord"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/lastfm"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/scrobble"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/session"
)

// StartListening starts each opt-in service after the active profile is known.
// Private sessions leave both existing offline queues untouched.
func (m *Model) StartListening() {
	if m.privateListening || m.client == nil || scrobble.PrivateListening() {
		return
	}
	if m.discord == nil {
		m.discord = discord.New(config.LoadDiscordAppID())
	}
	if m.listenBrainz != nil || m.scrobbler != nil {
		return
	}
	m.scrobbler, m.listenBrainz = scrobble.Terminal(session.OwnerOf(m.client).Key())
}

// Only the device producing local audio earns listens.
func (m *Model) observeListening() {
	if m.privateListening || (m.scrobbler == nil && m.listenBrainz == nil) || m.player == nil {
		return
	}
	play := m.lastfmPlay(m.player.State() == audio.Playing, m.player.PositionMS(), m.player.IsPreview())
	m.listenBrainz.Observe(play)
	m.scrobbler.Observe(play)
}

// lastfmPlay describes the current track for the scrobbler. Podcast episodes
// are not music and are never reported.
func (m *Model) lastfmPlay(playing bool, positionMS int64, preview bool) lastfm.Play {
	if m.episodeMode {
		return lastfm.Play{}
	}
	t, ok := m.q.Current()
	if !ok {
		return lastfm.Play{}
	}
	return lastfm.PlayOf(t, playing, positionMS, preview)
}
