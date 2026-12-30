package main

import (
	"github.com/Cycl0o0/OpenDeezer/v4/internal/audio"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/discord"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/history"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/lastfm"
	"github.com/Cycl0o0/OpenDeezer/v4/internal/scrobble"
)

var listening scrobble.Native

func listeningSample() (lastfm.Play, discord.State) {
	p := curPlayer()
	if p == nil {
		return lastfm.Play{}, discord.State{Status: "stopped"}
	}
	t, kind := currentTrackSnapshot()
	play := lastfmPlay(t, kind, routedRemote() != nil, p.State() == audio.Playing, p.PositionMS(), p.IsPreview())
	return play, desktopPresence(p)
}

// lastfmPlay describes the current track for the scrobbler. Two things are
// never reported: podcast episodes, which are not music, and playback routed to
// another device. In that case the current track mirrors the remote one while
// the local player is stopped, and the device playing the audio does its own
// scrobbling.
func lastfmPlay(t deezer.Track, kind string, routed, playing bool, positionMS int64, preview bool) lastfm.Play {
	if kind == history.KindEpisode || routed {
		return lastfm.Play{}
	}
	return lastfm.PlayOf(t, playing, positionMS, preview)
}
