package pluginapi

import (
	"time"

	"github.com/egoist/mygo"
	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/waygu-music-plugin/sdk/pluginapi/eq"
	"github.com/waygu-music-plugin/sdk/pluginapi/lyrics"
)

type RepeatMode int

const (
	RepeatOff RepeatMode = iota
	RepeatAll
	RepeatOne
)

// PlaybackControls is the audio engine's state and commands.
type PlaybackControls interface {
	Current() *Track
	Playing() bool
	Loading() bool
	Ready() bool
	Err() string
	Position() time.Duration
	Duration() time.Duration
	Downloaded() (float64, bool)
	TogglePlay()
	Prev()
	Next()
	Seek(time.Duration)
	Shuffle() bool
	ToggleShuffle()
	Repeat() RepeatMode
	CycleRepeat()
	Queue() []Track
	PlayOrder() ([]int, int)
	Jump(int)
	Lyrics() ([]lyrics.Line, bool)
	Stream() *Stream
	Levels() ([SpectrumBands]float32, bool)
	Radio() string
	EndRadio()
}

// WatchPlaybackPosition reschedules a view's playback timer on seeks, play
// and pause, or position changes while paused.
func WatchPlaybackPosition(p PlaybackControls, update func()) {
	type clockState struct {
		revision uint64
		position time.Duration
		playing  bool
	}
	clock, hasClock := p.(interface{ PositionRevision() uint64 })
	ui.Watch(func() clockState {
		state := clockState{playing: p.Playing()}
		if hasClock {
			state.revision = clock.PositionRevision()
		}
		if !state.playing || !hasClock {
			state.position = p.Position()
		}
		return state
	}, func(clockState, clockState) { update() })
}

// PlaybackLoadingText describes preparation if the host provides more detail.
func PlaybackLoadingText(p PlaybackControls) string {
	if detail, ok := p.(interface{ LoadingText() string }); ok {
		return detail.LoadingText()
	}
	return "正在缓冲…"
}

// DecodedArtwork keeps the cover and its blurred bitmap alive while displayed.
type DecodedArtwork interface {
	Bitmap() *ui.Bitmap
	Blurred() *ui.Bitmap
	Tint() mygostyle.Color
	Failed() bool
}

// DecodedArtworkView follows one mounted cover and its backdrop.
func DecodedArtworkView(host DesktopPlaybackServices, url string, size int, blurred bool, anchors ...ui.Element) func() DecodedArtwork {
	if len(anchors) != 0 {
		if reactive, ok := host.(interface {
			DecodedArtworkInView(string, int, bool, ui.Element) func() DecodedArtwork
		}); ok {
			return reactive.DecodedArtworkInView(url, size, blurred, anchors[0])
		}
	}
	if reactive, ok := host.(interface {
		DecodedArtworkView(string, int, bool) func() DecodedArtwork
	}); ok {
		return reactive.DecodedArtworkView(url, size, blurred)
	}
	art := host.DecodedArtwork(url, size, blurred)
	return func() DecodedArtwork { return art }
}

type Presentation struct {
	Smoke, Fog, LyricsStage, StageSparks bool
	StageStyle                           string
}

type DesktopLyricsState struct {
	Locked, PointerInside, ShowTranslation bool
	FontSize                               float32
	Color                                  int
	CustomColor                            string
	FontFamily                             string
}

// DesktopLyricsView follows the overlay settings and pointer state.
func DesktopLyricsView(host DesktopPlaybackServices) func() DesktopLyricsState {
	if reactive, ok := host.(interface{ DesktopLyricsView() DesktopLyricsState }); ok {
		return reactive.DesktopLyricsView
	}
	return host.DesktopLyricsState
}

type CastingDevice struct {
	ID, Name string
}

type CastingState struct {
	Available, Sending, Scanning bool
	Devices                      []CastingDevice
	Active                       *CastingDevice
	ScanTask, OutputTask         DesktopTask
}

// CastingView reads output and device discovery changes in a mounted control.
func CastingView(host DesktopPlaybackServices) func() CastingState {
	if reactive, ok := host.(interface{ CastingView() CastingState }); ok {
		return reactive.CastingView
	}
	return host.Casting
}

// DesktopPlaybackServices connects playback to a plugin's window.
type DesktopPlaybackServices interface {
	Playback() PlaybackControls
	Volume() float64
	SetVolume(float64)
	Presentation() Presentation
	SetLyricsPresentation(stage bool, style string, sparks bool)
	DecodedArtwork(url string, size int, blurred bool) DecodedArtwork
	SetMainWindowButtonsTheme(mygo.ThemeSource)
	DesktopLyricsVisible() bool
	ToggleDesktopLyrics()
	DesktopLyricsLocked() bool
	ToggleDesktopLyricsLock()
	DesktopLyricsState() DesktopLyricsState
	SetDesktopLyricsStyle(translation bool, size float32, color int)
	HideDesktopLyrics()
	Casting() CastingState
	ScanCastingDevices()
	SwitchPlaybackOutput(string)
	EqualizerAvailable() bool
	EqualizerSettings() eq.Settings
	ApplyEqualizer(eq.Settings)
}

// Audio decodes a second copy of the current track. Read returns
// interleaved PCM at SampleRate frames per second.
type Audio interface {
	SampleRate() int
	Channels() int
	Read(dst []float32) (int, error)
	// SetPosition goes to a frame, of SampleRate a second.
	SetPosition(frame int64) error
	Close() error
}

// PlaybackSession persists the queue and its paused playback position.
type PlaybackSession struct {
	Queue    []Track    `json:"queue"`
	Order    []int      `json:"order"`
	At       int        `json:"at"`
	Shuffle  bool       `json:"shuffle"`
	Repeat   RepeatMode `json:"repeat"`
	Position int64      `json:"position"` // milliseconds
	Radio    string     `json:"radio,omitempty"`
}

// ValidQueue reports whether the session identifies a current track in a complete play order.
func (s PlaybackSession) ValidQueue() bool {
	n := len(s.Queue)
	if n == 0 || len(s.Order) != n || s.At < 0 || s.At >= n {
		return false
	}
	seen := make([]bool, n)
	for _, i := range s.Order {
		if i < 0 || i >= n || seen[i] {
			return false
		}
		seen[i] = true
	}
	return true
}

// PlaybackContinuity provides paused queue restoration, resumable radio
// queues, and independent decoding for features such as transcription.
// Use it on the application thread during the activation that supplied it.
type PlaybackContinuity interface {
	LoadSession() (PlaybackSession, bool)
	Restore(PlaybackSession)
	RadioFrom(string, []Track, QueueFeed)
	AttachRadio(string, QueueFeed)
	OpenAudio() (Audio, error)
}
