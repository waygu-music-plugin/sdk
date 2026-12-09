package pluginapi

import "time"

// PlaybackViewState is the transport state that changes independently of
// the current song and its running playback clock.
type PlaybackViewState struct {
	Loading, Ready, Shuffle bool
	Repeat                  RepeatMode
	Duration                time.Duration
	Error, LoadingText      string
}

func ReadPlaybackView(p PlaybackControls) PlaybackViewState {
	return PlaybackViewState{
		Loading: p.Loading(), Ready: p.Ready(), Shuffle: p.Shuffle(), Repeat: p.Repeat(),
		Duration: p.Duration(), Error: p.Err(), LoadingText: PlaybackLoadingText(p),
	}
}

// QueueViewState identifies changes to the queue without reading its tracks.
type QueueViewState struct {
	Revision uint64
	At       int
	Shuffle  bool
}
