package desktop

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/waygu-music-plugin/sdk/pluginapi"
)

type lyricsSettingsHost struct {
	pluginapi.Services
	state       *ui.Signal[pluginapi.DesktopSettings]
	colorWrites int
}

func (h *lyricsSettingsHost) SetDesktopLyricsColor(color string) {
	h.colorWrites++
	h.state.Update(func(state pluginapi.DesktopSettings) pluginapi.DesktopSettings {
		state.DesktopLyricsColor = color
		return state
	})
}

func (h *lyricsSettingsHost) SetStatusLyrics(enabled bool) {
	h.state.Update(func(state pluginapi.DesktopSettings) pluginapi.DesktopSettings {
		state.StatusLyricsEnabled = enabled
		return state
	})
}

func (h *lyricsSettingsHost) SetTaskbarLyricsFontSize(size int) {
	h.state.Update(func(state pluginapi.DesktopSettings) pluginapi.DesktopSettings {
		state.TaskbarLyricsFontSize = size
		return state
	})
}

func (h *lyricsSettingsHost) SetTaskbarLyricsFontFamily(family string) {
	h.state.Update(func(state pluginapi.DesktopSettings) pluginapi.DesktopSettings {
		state.TaskbarLyricsFontFamily = family
		return state
	})
}

func (h *lyricsSettingsHost) SetLyricsFontFamily(family string) {
	h.state.Update(func(state pluginapi.DesktopSettings) pluginapi.DesktopSettings {
		state.LyricsFontFamily = family
		return state
	})
}

// Choosing a swatch only edits the draft until Apply, and resetting clears the override.
func TestLyricsSettingsApplyAndResetColor(t *testing.T) {
	host := &lyricsSettingsHost{state: ui.NewSignal(pluginapi.DesktopSettings{DesktopLyricsColorAvailable: true})}
	tester := ui.NewTester(func() {
		LyricsColorControl(host, host.state.Get, func() s.Color { return s.RGB(255, 116, 80) })
	}, 500, 500)
	defer tester.Close()
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	click("自定义桌面歌词颜色")
	click("Green")
	if host.colorWrites != 0 {
		t.Fatalf("choosing a swatch saved settings: %q", host.state.Peek().DesktopLyricsColor)
	}
	tester.Key(0, ui.KeyEscape)
	click("应用")
	if host.colorWrites != 1 || host.state.Peek().DesktopLyricsColor != "#22c55e" {
		t.Fatalf("applying the selected color saved %q after %d writes", host.state.Peek().DesktopLyricsColor, host.colorWrites)
	}
	click("恢复预设")
	if host.colorWrites != 2 || host.state.Peek().DesktopLyricsColor != "" {
		t.Fatalf("restoring the preset saved %q after %d writes", host.state.Peek().DesktopLyricsColor, host.colorWrites)
	}
}

// A keyboard adjustment to the taskbar lyrics slider updates the host's font size.
func TestTaskbarLyricsFontControlChangesSize(t *testing.T) {
	host := &lyricsSettingsHost{state: ui.NewSignal(pluginapi.DesktopSettings{
		TaskbarLyricsFontSize: pluginapi.TaskbarLyricsDefaultFontSize,
	})}
	tester := ui.NewTester(func() {
		TaskbarLyricsFontControl(host, host.state.Get)
	}, 300, 100)
	defer tester.Close()
	tester.Key(0, ui.KeyTab)
	tester.Key(0, ui.KeyRight)
	if got := host.state.Peek().TaskbarLyricsFontSize; got != pluginapi.TaskbarLyricsDefaultFontSize+1 {
		t.Fatalf("the host received size %d", got)
	}
}

// Choosing the shared lyric font writes the family to the host, and the default clears it.
func TestLyricsFontFamilyControlChangesFamily(t *testing.T) {
	var family string
	for _, installed := range ui.FontFamilies() {
		if !installed.Registered {
			family = installed.Name
			break
		}
	}
	if family == "" {
		t.Skip("no system fonts available")
	}
	host := &lyricsSettingsHost{state: ui.NewSignal(pluginapi.DesktopSettings{
		LyricsFontAvailable: true,
	})}
	tester := ui.NewTester(func() {
		LyricsFontFamilyControl(host, host.state.Get)
	}, 320, 500)
	defer tester.Close()
	for _, choice := range []struct{ label, family string }{
		{family, family},
		{"跟随默认", ""},
	} {
		if err := tester.Click("选择歌词字体"); err != nil {
			t.Fatal(err)
		}
		if err := tester.Click(choice.label); err != nil {
			t.Fatal(err)
		}
		if got := host.state.Peek().LyricsFontFamily; got != choice.family {
			t.Fatalf("the host received family %q, want %q", got, choice.family)
		}
	}
}
