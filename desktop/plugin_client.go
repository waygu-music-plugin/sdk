package desktop

import (
	"context"
	"encoding/json"
	"reflect"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/waygu-music-plugin/sdk/bridge"
	"github.com/waygu-music-plugin/sdk/pluginapi"
	"github.com/waygu-music-plugin/sdk/pluginapi/artwork"
	"github.com/waygu-music-plugin/sdk/pluginapi/eq"
	"github.com/waygu-music-plugin/sdk/pluginapi/lyrics"
	"github.com/waygu-music-plugin/sdk/pluginapi/network"
	"github.com/waygu-music-plugin/sdk/protocol"
)

// The child reads snapshots locally while drawing. Commands use an ordered
// queue so an RPC round trip never blocks the UI event loop.
type pluginClientServices struct {
	child            *pluginChild
	state            bridge.PluginSnapshot
	desktopView      *ui.Signal[pluginapi.DesktopSettings]
	castingView      *ui.Signal[pluginapi.CastingState]
	decoderView      *ui.Signal[pluginapi.DecoderStatus]
	trackView        *ui.Signal[*pluginapi.Track]
	queueView        *ui.Signal[pluginapi.QueueViewState]
	mediaView        *ui.Signal[uint64]
	pausedPosition   *ui.Signal[time.Duration]
	positionRevision *ui.Signal[uint64]
	playingView      *ui.Signal[bool]
	statusView       *ui.Signal[pluginapi.PlaybackViewState]
	volumeView       *ui.Signal[float64]
	updated          time.Time
	commands         chan bridge.PluginHostCall
	art              *artwork.Cache
	artworkScale     float32
	window           atomic.Pointer[mygo.Window]
	toast            string
	toastView        *ui.Signal[string]
	eqView           *ui.Signal[bool]
	lyrics           LyricsWindow
	pagination       map[string]*pluginFeed
	nextPage         uint64
}

type pluginFeed struct {
	next pluginapi.QueueFeed
}

func newPluginClientServices(child *pluginChild, state bridge.PluginSnapshot) *pluginClientServices {
	s := &pluginClientServices{
		child: child, state: state, updated: time.Now(), commands: make(chan bridge.PluginHostCall, 128),
		pagination: make(map[string]*pluginFeed), desktopView: ui.NewSignal(state.Desktop),
		toastView: ui.NewSignal(""), eqView: ui.NewSignal(state.EQAvailable),
		castingView: ui.NewSignalFunc(state.Casting, func(a, b pluginapi.CastingState) bool { return reflect.DeepEqual(a, b) }),
		decoderView: ui.NewSignalFunc(state.Decoder, func(a, b pluginapi.DecoderStatus) bool { return reflect.DeepEqual(a, b) }),
		queueView:   ui.NewSignal(queueViewFromSnapshot(state)),
		mediaView:   ui.NewSignal(uint64(0)), pausedPosition: ui.NewSignal(state.Position),
		positionRevision: ui.NewSignal(state.PositionRevision),
		trackView:        ui.NewSignal(state.Current), playingView: ui.NewSignal(state.Playing),
		statusView: ui.NewSignal(playbackViewFromSnapshot(state)), volumeView: ui.NewSignal(state.Volume),
	}
	s.lyrics.Configure(pluginapi.DefaultDesktopLyricsPreferences(), func(prefs pluginapi.DesktopLyricsPreferences) {
		s.send(bridge.PluginHostCall{Action: protocol.HostSaveDesktopLyrics, DesktopLyrics: bridge.WireDesktopLyricsPrefs(prefs)})
	})
	s.art = artwork.NewCache(s.Post, func(fn func()) {
		mygo.RunOnMain(func() {
			if child.ctx.Err() == nil {
				fn()
			}
		})
	})
	go s.writeCommands()
	return s
}

func (s *pluginClientServices) writeCommands() {
	for {
		select {
		case <-s.child.ctx.Done():
			return
		case cmd := <-s.commands:
			ctx, cancel := context.WithTimeout(s.child.ctx, 5*time.Second)
			deadline, _ := ctx.Deadline()
			cmd.DeadlineNano = deadline.UnixNano()
			var reply bridge.PluginHostReply
			err := s.child.callHost(ctx, cmd, &reply)
			cancel()
			if err == nil {
				err = reply.Failure.Err()
			}
			if err != nil && s.child.ctx.Err() == nil {
				s.Post(func() { s.Toast(err.Error()) })
			}
		}
	}
}

func (s *pluginClientServices) send(in bridge.PluginHostCall) {
	in.Scope = s.child.scope
	select {
	case s.commands <- in:
	case <-s.child.ctx.Done():
	default:
		s.Post(func() { s.Toast("宿主暂时无法接收插件请求") })
	}
}

// PluginEntrySwitcher is an optional service for packages that provide more than one connection type.
type PluginEntrySwitcher interface {
	CanSwitchPluginEntry() bool
	SwitchPluginEntry(string)
}

func (s *pluginClientServices) CanSwitchPluginEntry() bool { return s.child.entrySwitch }

func (s *pluginClientServices) SwitchPluginEntry(id string) {
	if s.child.entrySwitch {
		s.send(bridge.PluginHostCall{Action: "plugin-entry", Text: id})
	}
}

func (s *pluginClientServices) action(name string) { s.send(bridge.PluginHostCall{Action: name}) }

func (s *pluginClientServices) Post(fn func()) {
	if win := s.window.Load(); win != nil {
		win.Update(func() {
			if s.child.ctx.Err() == nil {
				fn()
				s.Invalidate()
			}
		})
	}
}

func (s *pluginClientServices) Invalidate() {
	if s.child.main != nil {
		s.child.main.Invalidate()
	}
	for _, window := range s.child.aux {
		window.Invalidate()
	}
	s.lyrics.Invalidate()
}

func (s *pluginClientServices) ShowMain() { s.child.showMain() }
func (s *pluginClientServices) Toast(text string) {
	s.toast = text
	if s.toastView != nil {
		s.toastView.Set(text)
	}
}
func (s *pluginClientServices) ToastView() string { return s.toastView.Get() }

func (s *pluginClientServices) TakeToast() string {
	text := s.toast
	s.toast = ""
	if s.toastView != nil {
		s.toastView.Set("")
	}
	return text
}

func (s *pluginClientServices) OpenSettings() {
	p := s.child
	const id = pluginapi.SettingsWindow
	if p.windows[id].Root == nil {
		return
	}
	win := p.aux[id]
	if win == nil {
		win = p.window(id, false)
		p.aux[id] = win
		win.OnClosed(func() { delete(p.aux, id) })
	}
	win.Show()
	win.Focus()
}

func (s *pluginClientServices) CloseSettings() {
	if window := s.child.aux[pluginapi.SettingsWindow]; window != nil {
		window.Close()
	}
}

func (s *pluginClientServices) DesktopLyricsVisible() bool {
	return s.lyrics.Visible()
}

func (s *pluginClientServices) HideDesktopLyrics() {
	s.lyrics.Hide()
	s.Invalidate()
}

func (s *pluginClientServices) ToggleDesktopLyrics() {
	p := s.child
	if p.windows[pluginapi.DesktopLyricsWindow].Root == nil {
		return
	}
	if !s.lyrics.IsOpen() {
		s.lyrics.Open(p.windowOptions(pluginapi.DesktopLyricsWindow, true), func() bool { return p.quitting })
	}
	s.lyrics.Toggle()
	s.Invalidate()
}

func (s *pluginClientServices) DesktopLyricsLocked() bool { return s.lyrics.State().Locked }
func (s *pluginClientServices) DesktopLyricsView() pluginapi.DesktopLyricsState {
	state := s.lyrics.View()
	prefs := s.DesktopSettingsView()
	state.CustomColor, state.FontFamily = prefs.DesktopLyricsColor, prefs.LyricsFontFamily
	return state
}

func (s *pluginClientServices) DesktopLyricsState() pluginapi.DesktopLyricsState {
	state := s.lyrics.State()
	state.CustomColor = s.state.Desktop.DesktopLyricsColor
	state.FontFamily = s.state.Desktop.LyricsFontFamily
	return state
}
func (s *pluginClientServices) ToggleDesktopLyricsLock() {
	s.lyrics.ToggleLock()
	s.Invalidate()
}
func (s *pluginClientServices) SetDesktopLyricsStyle(translation bool, size float32, color int) {
	s.lyrics.SetStyle(translation, size, color)
}
func (s *pluginClientServices) SetMainWindowButtonsTheme(theme mygo.ThemeSource) {
	if s.child.main != nil {
		s.child.main.SetWindowButtonsTheme(theme)
	}
}

func (s *pluginClientServices) CurrentPlatform() pluginapi.ID { return s.child.entry.ID }

func (s *pluginClientServices) DecodedArtwork(raw string, size int, blur bool) pluginapi.DecodedArtwork {
	url := network.ArtworkRequestURL(raw, size)
	if art := s.art.Get(network.ArtworkCacheKey(url, size), url, blur, size); art != nil {
		return art
	}
	return nil
}
func (s *pluginClientServices) DecodedArtworkView(raw string, size int, blur bool) func() pluginapi.DecodedArtwork {
	return s.decodedArtworkView(raw, size, blur, artwork.WindowVisible())
}

func (s *pluginClientServices) DecodedArtworkInView(raw string, size int, blur bool, anchor ui.Element) func() pluginapi.DecodedArtwork {
	return s.decodedArtworkView(raw, size, blur, artwork.Visible(anchor))
}

func (s *pluginClientServices) decodedArtworkView(raw string, size int, blur bool, visible func() bool) func() pluginapi.DecodedArtwork {
	url := network.ArtworkRequestURL(raw, size)
	read := s.art.WatchArtworkVisible(network.ArtworkCacheKey(url, size), url, size, blur, visible)
	return func() pluginapi.DecodedArtwork {
		if art := read(); art != nil {
			return art
		}
		return nil
	}
}

func (s *pluginClientServices) Artwork(raw string, size int) (*ui.Bitmap, bool) {
	if raw == "" {
		return nil, true
	}
	url := network.ArtworkRequestURL(raw, size)
	if art := s.art.GetBitmap(network.ArtworkCacheKey(url, size), url, size); art != nil {
		return art.Bitmap(), true
	}
	return nil, false
}

func (s *pluginClientServices) ArtworkView(raw string, size int) func() *ui.Bitmap {
	url := network.ArtworkRequestURL(raw, size)
	return s.art.WatchBitmapVisible(network.ArtworkCacheKey(url, size), url, size, artwork.WindowVisible())
}

func (s *pluginClientServices) ArtworkInView(raw string, size int, anchor ui.Element) func() *ui.Bitmap {
	if raw == "" {
		return func() *ui.Bitmap { return nil }
	}
	return s.art.WatchThumbnail(anchor, size, func() float32 { return s.artworkScale }, func(side int) (string, string) {
		url := network.ArtworkRequestURL(raw, side)
		return network.ArtworkCacheKey(url, side), url
	})
}

func (s *pluginClientServices) CopyText(text string) {
	_ = mygo.Clipboard.Write(transfer.TextData(text))
}
func (s *pluginClientServices) GlobalSearchHistory() []string {
	return s.state.Search
}
func (s *pluginClientServices) RememberGlobalSearch(q string) {
	s.send(bridge.PluginHostCall{Action: "history-add", Text: q})
}
func (s *pluginClientServices) ClearSearchHistory() { s.action("history-clear") }

func (s *pluginClientServices) DesktopSettings() pluginapi.DesktopSettings { return s.state.Desktop }

func (s *pluginClientServices) DesktopSettingsView() pluginapi.DesktopSettings {
	return s.desktopView.Get()
}
func (s *pluginClientServices) ApplyDesktopPreferences(p pluginapi.DesktopPreferences) {
	previous := s.state.Desktop.Preferences
	s.state.Desktop.Preferences = p
	s.desktopView.Set(s.state.Desktop)
	if p.Appearance != previous.Appearance {
		ApplyAppearance(p.Appearance)
	}
	patch := bridge.WireDesktopPreferences(previous).Changes(bridge.WireDesktopPreferences(p))
	if patch.Fields != 0 {
		s.send(bridge.PluginHostCall{Action: protocol.HostPatchDesktopPreferences, DesktopPatch: patch})
	}
}
func (s *pluginClientServices) SetDesktopLyricsColor(color string) {
	if s.state.Desktop.DesktopLyricsColorAvailable {
		s.send(bridge.PluginHostCall{Action: protocol.HostSetDesktopLyricsColor, Text: color})
	}
}

func (s *pluginClientServices) SetStatusLyrics(enabled bool) {
	if s.state.Desktop.StatusLyricsAvailable {
		s.send(bridge.PluginHostCall{Action: protocol.HostSetStatusLyrics, Flag: enabled})
	}
}

func (s *pluginClientServices) SetTaskbarLyricsFontSize(size int) {
	if s.state.Desktop.TaskbarLyricsFontSize != 0 {
		s.send(bridge.PluginHostCall{Action: protocol.HostSetTaskbarLyricsFontSize, Index: size})
	}
}

func (s *pluginClientServices) SetTaskbarLyricsFontFamily(family string) {
	if s.state.Desktop.TaskbarLyricsFontSize != 0 {
		s.send(bridge.PluginHostCall{Action: protocol.HostSetTaskbarLyricsFontFamily, Text: family})
	}
}

func (s *pluginClientServices) SetLyricsFontFamily(family string) {
	if s.state.Desktop.LyricsFontAvailable {
		s.send(bridge.PluginHostCall{Action: protocol.HostSetLyricsFontFamily, Text: family})
	}
}

func (s *pluginClientServices) ClearAudioCache() { s.action("clear-cache") }
func (s *pluginClientServices) DecoderStatusView() pluginapi.DecoderStatus {
	return s.decoderView.Get()
}

func (s *pluginClientServices) DecoderStatus() pluginapi.DecoderStatus {
	return s.state.Decoder
}
func (s *pluginClientServices) StartDecoderDownload() { s.action("decoder-download") }
func (s *pluginClientServices) CancelDecoderDownload() {
	s.send(bridge.PluginHostCall{Action: "decoder-cancel", TaskID: s.state.Decoder.DownloadTask.ID})
}
func (s *pluginClientServices) DeleteDecoder() { s.action("decoder-delete") }
func (s *pluginClientServices) SetUpdateChecks(on bool) {
	s.send(bridge.PluginHostCall{Action: "update-auto", Flag: on})
}
func (s *pluginClientServices) SetUpdateDownloads(on bool) {
	s.send(bridge.PluginHostCall{Action: "update-download", Flag: on})
}
func (s *pluginClientServices) CheckForUpdates() { s.action("update-check") }
func (s *pluginClientServices) Volume() float64 {
	if s.volumeView == nil {
		return s.state.Volume
	}
	return s.volumeView.Get()
}
func (s *pluginClientServices) SetVolume(n float64) {
	s.state.Volume = n
	if s.volumeView != nil {
		s.volumeView.Set(n)
	}
	s.send(bridge.PluginHostCall{Action: "volume", Number: n})
}
func (s *pluginClientServices) Presentation() pluginapi.Presentation { return s.state.Presentation }
func (s *pluginClientServices) SetLyricsPresentation(stage bool, style string, sparks bool) {
	view := s.state.Presentation
	view.LyricsStage, view.StageStyle, view.StageSparks = stage, style, sparks
	s.state.Presentation = view
	s.send(bridge.PluginHostCall{Action: "presentation", View: view})
}
func (s *pluginClientServices) CastingView() pluginapi.CastingState {
	return s.castingView.Get()
}

func (s *pluginClientServices) Casting() pluginapi.CastingState { return s.state.Casting }
func (s *pluginClientServices) ScanCastingDevices()             { s.action("cast-scan") }
func (s *pluginClientServices) SwitchPlaybackOutput(id string) {
	s.send(bridge.PluginHostCall{Action: "cast-output", Text: id})
}
func (s *pluginClientServices) EqualizerAvailable() bool { return s.eqView.Get() }
func (s *pluginClientServices) EqualizerSettings() eq.Settings {
	return s.state.EQ
}
func (s *pluginClientServices) ApplyEqualizer(p eq.Settings) {
	s.state.EQ = p
	s.send(bridge.PluginHostCall{Action: "equalizer", EQ: p})
}

func (s *pluginClientServices) Player() pluginapi.PlayerPort         { return s }
func (s *pluginClientServices) Playback() pluginapi.PlaybackControls { return s }
func (s *pluginClientServices) PlaybackLevels() ([pluginapi.SpectrumBands]float32, bool) {
	return s.Levels()
}
func (s *pluginClientServices) Current() *pluginapi.Track {
	if s.trackView == nil {
		return s.state.Current
	}
	return s.trackView.Get()
}
func (s *pluginClientServices) Playing() bool {
	if s.playingView == nil {
		return s.state.Playing
	}
	return s.playingView.Get()
}
func playbackViewFromSnapshot(state bridge.PluginSnapshot) pluginapi.PlaybackViewState {
	return pluginapi.PlaybackViewState{
		Loading: state.Loading, Ready: state.Ready, Shuffle: state.Shuffle,
		Repeat: state.Repeat, Duration: state.Duration, Error: state.Error,
	}
}
func (s *pluginClientServices) playbackStatus() pluginapi.PlaybackViewState {
	if s.statusView == nil {
		return playbackViewFromSnapshot(s.state)
	}
	return s.statusView.Get()
}
func (s *pluginClientServices) Loading() bool { return s.playbackStatus().Loading }
func (s *pluginClientServices) Ready() bool   { return s.playbackStatus().Ready }
func (s *pluginClientServices) Err() string   { return s.playbackStatus().Error }
func (s *pluginClientServices) PositionRevision() uint64 {
	if s.positionRevision == nil {
		return s.state.PositionRevision
	}
	return s.positionRevision.Get()
}

func (s *pluginClientServices) Position() time.Duration {
	if !s.Playing() && s.pausedPosition != nil {
		s.pausedPosition.Get()
	}
	pos := s.state.Position
	if s.state.Playing && s.state.Ready && !s.state.Loading && !s.state.Casting.Sending {
		pos += time.Since(s.updated)
	}
	if s.state.Duration > 0 {
		pos = min(pos, s.state.Duration)
	}
	return pos
}
func (s *pluginClientServices) Duration() time.Duration { return s.playbackStatus().Duration }
func (s *pluginClientServices) Downloaded() (float64, bool) {
	return s.state.Downloaded, s.state.DownloadKnown
}
func (s *pluginClientServices) TogglePlay() { s.action("resume-pause") }
func (s *pluginClientServices) Prev()       { s.action("previous") }
func (s *pluginClientServices) Next()       { s.action("next") }
func (s *pluginClientServices) Seek(pos time.Duration) {
	s.send(bridge.PluginHostCall{Action: "seek", Position: pos, HasRevision: true, Attempt: s.state.Attempt})
}
func (s *pluginClientServices) Shuffle() bool  { return s.playbackStatus().Shuffle }
func (s *pluginClientServices) ToggleShuffle() { s.action("shuffle") }
func (s *pluginClientServices) SetShuffle(on bool) {
	s.send(bridge.PluginHostCall{Action: "set-shuffle", Flag: on})
}
func (s *pluginClientServices) Repeat() pluginapi.RepeatMode { return s.playbackStatus().Repeat }
func (s *pluginClientServices) CycleRepeat()                 { s.action("repeat") }
func queueViewFromSnapshot(state bridge.PluginSnapshot) pluginapi.QueueViewState {
	return pluginapi.QueueViewState{Revision: state.QueueRevision, At: state.At, Shuffle: state.Shuffle}
}

func (s *pluginClientServices) Queue() []pluginapi.Track {
	if s.queueView != nil {
		s.queueView.Get()
	}
	return s.state.Queue
}

func (s *pluginClientServices) PlayOrder() ([]int, int) {
	if s.queueView != nil {
		s.queueView.Get()
	}
	return s.state.Order, s.state.At
}
func (s *pluginClientServices) Jump(i int) {
	s.send(bridge.PluginHostCall{Action: "jump", Index: i, HasRevision: true, QueueRevision: s.state.QueueRevision})
}
func (s *pluginClientServices) followMedia() {
	if s.mediaView != nil {
		s.mediaView.Get()
	}
}

func (s *pluginClientServices) Lyrics() ([]lyrics.Line, bool) {
	s.followMedia()
	return s.state.Lyrics, s.state.LyricsLoaded
}

func (s *pluginClientServices) Stream() *pluginapi.Stream {
	s.followMedia()
	return s.state.Stream.Stream()
}
func (s *pluginClientServices) Levels() ([pluginapi.SpectrumBands]float32, bool) {
	return s.state.Levels, s.state.LevelsLive
}
func (s *pluginClientServices) Radio() string {
	s.followMedia()
	return s.state.Radio
}
func (s *pluginClientServices) EndRadio() { s.action("end-radio") }

func (s *pluginClientServices) PlayQueue(tracks []pluginapi.Track, at int) {
	clear(s.pagination)
	s.send(bridge.PluginHostCall{Action: "play", Tracks: tracks, Index: at})
}

func (s *pluginClientServices) AppendQueue(tracks []pluginapi.Track) {
	s.send(bridge.PluginHostCall{Action: "append", Tracks: tracks})
}

func (s *pluginClientServices) attachFeed(more pluginapi.QueueFeed) string {
	clear(s.pagination)
	if more == nil {
		return ""
	}
	s.nextPage++
	id := strconv.FormatUint(s.nextPage, 10)
	s.pagination[id] = &pluginFeed{next: more}
	return id
}

func (s *pluginClientServices) feed(id string) *pluginFeed {
	return s.pagination[id]
}

func (s *pluginClientServices) PlayList(tracks []pluginapi.Track, at int, more pluginapi.QueueFeed) {
	s.send(bridge.PluginHostCall{Action: "play", Tracks: tracks, Index: at, Feed: s.attachFeed(more)})
}

func (s *pluginClientServices) PlayRadio(name string, tracks []pluginapi.Track, more pluginapi.QueueFeed) {
	s.send(bridge.PluginHostCall{Action: "radio-play", Text: name, Tracks: tracks, Feed: s.attachFeed(more)})
}

var _ pluginapi.Services = (*pluginClientServices)(nil)

// AudioPreferencesChanged updates the active host without blocking the UI.
func (s *pluginClientServices) AudioPreferencesChanged(p pluginapi.AudioPreferences) {
	data, err := json.Marshal(p)
	if err == nil {
		s.send(bridge.PluginHostCall{Action: protocol.HostAudioPreferences, Settings: data})
	}
}
