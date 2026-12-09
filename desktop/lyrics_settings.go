package desktop

import (
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/waygu-music-plugin/sdk/pluginapi"
)

// ParseLyricsColor accepts an opaque RRGGBB color with a leading hash.
func ParseLyricsColor(value string) (s.Color, bool) {
	value, ok := strings.CutPrefix(value, "#")
	if !ok || len(value) != 6 {
		return s.Color{}, false
	}
	bytes, err := hex.DecodeString(value)
	if err != nil {
		return s.Color{}, false
	}
	return s.RGB(bytes[0], bytes[1], bytes[2]), true
}

// LyricsColor returns the custom color when it is set.
func LyricsColor(value string, fallback s.Color) s.Color {
	if color, ok := ParseLyricsColor(value); ok {
		return color
	}
	return fallback
}

// LyricsColorControl lets the user preview a color before writing settings.
func LyricsColorControl(host pluginapi.Services, state func() pluginapi.DesktopSettings, preset func() s.Color) {
	settings, ok := host.(pluginapi.LyricsSettingsServices)
	if !ok {
		return
	}
	ui.Show(func() bool { return state().DesktopLyricsColorAvailable }, func() {
		saved := func() s.Color {
			p := preset()
			return LyricsColor(state().DesktopLyricsColor, s.RGB(p.R, p.G, p.B))
		}
		draft := ui.NewSignal(ui.Untrack(saved))
		ui.Watch(saved, func(color, _ s.Color) { draft.Set(color) })
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.ColorWell(draft).Key("picker").Label("自定义桌面歌词颜色")
			ui.Button("应用").Key("apply").Disabled(func() bool { return draft.Get() == saved() }).OnClick(func() {
				color := draft.Peek()
				settings.SetDesktopLyricsColor(fmt.Sprintf("#%02x%02x%02x", color.R, color.G, color.B))
			})
			ui.Button("恢复预设").Key("reset").Disabled(func() bool {
				return state().DesktopLyricsColor == ""
			}).OnClick(func() { settings.SetDesktopLyricsColor("") })
		})
	})
}

// StatusLyricsControl reflects the host-owned taskbar lyrics setting.
func StatusLyricsControl(host pluginapi.Services, state func() pluginapi.DesktopSettings) {
	settings, ok := host.(pluginapi.LyricsSettingsServices)
	if !ok {
		return
	}
	ui.Show(func() bool { return state().StatusLyricsAvailable }, func() {
		value := func() bool { return state().StatusLyricsEnabled }
		enabled := ui.NewSignal(ui.Untrack(value))
		ui.Watch(value, func(v, _ bool) { enabled.Set(v) })
		ui.Switch(enabled, "任务栏歌词").OnChange(func() { settings.SetStatusLyrics(enabled.Peek()) })
	})
}

// TaskbarLyricsFontControl adjusts the host's resizable taskbar lyrics font.
func TaskbarLyricsFontControl(host pluginapi.Services, state func() pluginapi.DesktopSettings) {
	settings, ok := host.(pluginapi.TaskbarLyricsFontServices)
	if !ok {
		return
	}
	ui.Show(func() bool { return state().TaskbarLyricsFontSize != 0 }, func() {
		value := func() float64 { return float64(state().TaskbarLyricsFontSize) }
		size := ui.NewSignal(ui.Untrack(value))
		ui.Watch(value, func(v, _ float64) { size.Set(v) })
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.StepSlider(size, pluginapi.TaskbarLyricsMinFontSize, pluginapi.TaskbarLyricsMaxFontSize, 1).Key("slider").
				Style(s.Width(120)).Label("任务栏歌词字号").OnChange(func() {
				settings.SetTaskbarLyricsFontSize(int(size.Peek()))
			})
			ui.Text(func() string { return strconv.Itoa(int(size.Get())) }).Key("size").Style(s.SingleLine(true))
		})
	})
}

// TaskbarLyricsFontFamilyControl lets the listener choose an installed font.
func TaskbarLyricsFontFamilyControl(host pluginapi.Services, state func() pluginapi.DesktopSettings) {
	settings, ok := host.(pluginapi.TaskbarLyricsFontServices)
	if !ok {
		return
	}
	ui.Show(func() bool { return state().TaskbarLyricsFontSize != 0 }, func() {
		lyricsFontFamilyControl(func() string { return state().TaskbarLyricsFontFamily }, "选择任务栏歌词字体", settings.SetTaskbarLyricsFontFamily)
	})
}

// LyricsFontFamilyControl picks the shared font for the app's lyric surfaces.
func LyricsFontFamilyControl(host pluginapi.Services, state func() pluginapi.DesktopSettings) {
	settings, ok := host.(pluginapi.LyricsFontServices)
	if !ok {
		return
	}
	ui.Show(func() bool { return state().LyricsFontAvailable }, func() {
		lyricsFontFamilyControl(func() string { return state().LyricsFontFamily }, "选择歌词字体", settings.SetLyricsFontFamily)
	})
}

func lyricsFontFamilyControl(current func() string, label string, set func(string)) {
	const defaultFont = "跟随默认"
	families := ui.FontFamilies()
	options := make([]string, 1, len(families)+2)
	options[0] = defaultFont
	installed := make(map[string]bool, len(families))
	for _, family := range families {
		if !family.Registered {
			options = append(options, family.Name)
			installed[family.Name] = true
		}
	}
	display := func() string {
		family := current()
		switch {
		case family == "":
			return defaultFont
		case installed[family]:
			return family
		default:
			return family + "（不可用）"
		}
	}
	selected := ui.NewSignal(ui.Untrack(display))
	ui.Watch(display, func(v, _ string) { selected.Set(v) })
	ui.Select(selected, func() []string {
		if family := current(); family != "" && !installed[family] {
			return append(options[:len(options):len(options)], family+"（不可用）")
		}
		return options
	}).Style(s.Width(170)).Label(label).OnChange(func() {
		family := selected.Peek()
		if family == defaultFont {
			set("")
		} else if installed[family] {
			set(family)
		}
	})
}
