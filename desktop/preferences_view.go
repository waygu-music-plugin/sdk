package desktop

import (
	"fmt"
	"path/filepath"
	"runtime"
	"slices"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/waygu-music-plugin/sdk/pluginapi"
)

type PreferencesViewOptions struct {
	Background, Muted, Border s.Color
	LyricsPreset              func() s.Color
	EqualizerIcon             *ui.SVG
	Provider                  func(group func(string, func()), row func(string, string, string, func()))
}

type preferenceRows struct{ options PreferencesViewOptions }

func (v preferenceRows) group(title string, rows func()) {
	ui.Text(title).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(v.options.Muted), s.Margin(14, 4, 4, 4))
	ui.Column().Style(s.Radius(12), s.Background(v.options.Background), s.BorderWidth(1), s.BorderColor(v.options.Border)).
		Dividers(s.Rule{Width: 1, Color: v.options.Border}).Children(rows)
}

func (v preferenceRows) row(key, label, description string, control func()) {
	v.liveRow(key, label, func() string { return description }, control)
}

func (v preferenceRows) liveRow(key, label string, description func() string, control func()) {
	ui.Row().Key(key).Style(s.Padding(12, 16), s.Gap(16), s.Align(s.Center), s.MinHeight(48)).Children(func() {
		ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(3)).Children(func() {
			ui.Text(label).Style(s.FontSize(13.5), s.FontWeight(500))
			ui.Show(func() bool { return description() != "" }, func() {
				ui.Text(description).Style(s.FontSize(12), s.TextColor(v.options.Muted))
			})
		})
		control()
	})
}

// PreferencesView mounts the platform preferences in the provider's own theme.
func PreferencesView(host pluginapi.Services, options PreferencesViewOptions) {
	v := preferenceRows{options}
	read := pluginapi.DesktopSettingsView(host)
	prefs := ui.NewMemo(func() pluginapi.DesktopPreferences { return read().Preferences })
	apply := func(change func(*pluginapi.DesktopPreferences)) {
		p := prefs.Get()
		change(&p)
		host.ApplyDesktopPreferences(p)
	}
	preferenceSwitch := func(key, label string, field func(*pluginapi.DesktopPreferences) *bool) ui.Element {
		return boundSwitch(key, label, func() bool {
			p := prefs.Get()
			return *field(&p)
		}, func(on bool) { apply(func(p *pluginapi.DesktopPreferences) { *field(p) = on }) })
	}

	if options.Provider != nil {
		options.Provider(v.group, v.row)
	}
	v.audio(host, prefs.Get, apply, preferenceSwitch)
	v.group("缓存", func() {
		v.liveRow("shared-cache", "歌曲缓存", func() string { return cacheUsage(read().CacheUsed) }, func() {
			labels := []string{"关闭", "1 GB", "2 GB", "5 GB", "10 GB"}
			limits := []int{0, 1024, 2048, 5120, 10240}
			boundSelect("shared-cache-select", "歌曲缓存", 150, labels, func() string {
				if i := slices.Index(limits, prefs.Get().CacheMB); i >= 0 {
					return labels[i]
				}
				return ""
			}, func(value string) {
				if i := slices.Index(labels, value); i >= 0 {
					apply(func(p *pluginapi.DesktopPreferences) { p.CacheMB = limits[i] })
				}
			})
		})
		v.liveRow("shared-cache-clear", "清除缓存", func() string {
			if message := read().CacheTask.Message; message != "" {
				return message
			}
			return "删除本机保存的歌曲"
		}, func() {
			ui.Button("清除").Key("shared-cache-clear-button").Disabled(func() bool {
				state := read()
				return state.CacheUsed <= 0 || state.CacheTask.Running()
			}).OnClick(host.ClearAudioCache)
		})
	})
	v.group("外观", func() {
		v.row("shared-appearance", "外观", "跟随系统或固定主题", func() {
			modes := []string{"system", "light", "dark"}
			current := func() int { return max(0, slices.Index(modes, prefs.Get().Appearance)) }
			choice := ui.NewSignal(current())
			ui.Watch(current, func(i, _ int) { choice.Set(i) })
			Segmented(choice, "跟随系统", "浅色", "深色").OnChange(func() {
				apply(func(p *pluginapi.DesktopPreferences) { p.Appearance = modes[choice.Get()] })
			})
		})
	})
	if runtime.GOOS == "darwin" {
		v.group("应用图标", func() {
			v.row("shared-app-icon", "应用图标", "显示在菜单栏时使用的图标", func() {
				ids := []string{"dock-and-menubar", "dock", "menubar"}
				labels := []string{"程序坞与菜单栏", "仅程序坞", "仅菜单栏"}
				boundSelect("shared-app-icon-select", "应用图标", 150, labels, func() string {
					return labels[max(0, slices.Index(ids, prefs.Get().AppIcon))]
				}, func(value string) {
					if i := slices.Index(labels, value); i >= 0 {
						apply(func(p *pluginapi.DesktopPreferences) { p.AppIcon = ids[i] })
					}
				})
			})
		})
	}
	ui.Show(func() bool {
		state := read()
		return state.DesktopLyricsColorAvailable || state.StatusLyricsAvailable || state.LyricsFontAvailable
	}, func() {
		v.group("歌词", func() {
			ui.Show(func() bool { return read().LyricsFontAvailable }, func() {
				v.row("shared-lyrics-font-family", "歌词字体", "", func() { LyricsFontFamilyControl(host, read) })
			})
			ui.Show(func() bool { return read().DesktopLyricsColorAvailable }, func() {
				v.row("shared-lyrics-color", "桌面歌词颜色", "", func() { LyricsColorControl(host, read, options.LyricsPreset) })
			})
			ui.Show(func() bool { return read().StatusLyricsAvailable }, func() {
				v.row("shared-status-lyrics", "任务栏歌词", "在系统任务栏或菜单栏显示歌词", func() { StatusLyricsControl(host, read) })
			})
			ui.Show(func() bool { return read().TaskbarLyricsFontSize > 0 }, func() {
				v.row("shared-taskbar-lyrics-font", "任务栏歌词字号", "", func() { TaskbarLyricsFontControl(host, read) })
			})
		})
	})
	ui.Show(func() bool { return read().NotchAvailable }, func() {
		v.group("刘海播放器", func() {
			v.row("shared-notch", "显示刘海播放器", "在屏幕顶部显示迷你播放器", func() {
				preferenceSwitch("shared-notch-switch", "显示刘海播放器", func(p *pluginapi.DesktopPreferences) *bool { return &p.Notch })
			})
			disabled := func() bool { return !prefs.Get().Notch }
			v.row("shared-notch-activity", "播放时显示实时活动", "显示封面与波形", func() {
				preferenceSwitch("shared-notch-activity-switch", "播放时显示实时活动", func(p *pluginapi.DesktopPreferences) *bool { return &p.NotchActivity }).Disabled(disabled)
			})
			v.row("shared-notch-virtual", "在无刘海的屏幕上常驻显示", "关闭时，将鼠标移至屏幕顶部中央即可唤出", func() {
				preferenceSwitch("shared-notch-virtual-switch", "在无刘海的屏幕上常驻显示", func(p *pluginapi.DesktopPreferences) *bool { return &p.NotchVirtual }).Disabled(disabled)
			})
		})
	})
	v.group("实验性功能", func() {
		v.row("shared-smoke", "进度条烟雾特效", "播放时进度条化作随音乐起伏的光点", func() {
			preferenceSwitch("shared-smoke-switch", "进度条烟雾特效", func(p *pluginapi.DesktopPreferences) *bool { return &p.Smoke })
		})
		v.row("shared-fog", "烟雾背景", "播放页背景随封面色调缓缓升起", func() {
			preferenceSwitch("shared-fog-switch", "烟雾背景", func(p *pluginapi.DesktopPreferences) *bool { return &p.Fog })
		})
	})
	version := "当前版本 " + mygo.App.Version()
	ui.Show(func() bool { return read().Updates }, func() {
		v.group("更新", func() {
			v.row("shared-update-checks", "自动检查更新", "每天检查一次是否有新版本", func() {
				boundSwitch("shared-update-checks-switch", "自动检查更新", func() bool { return read().UpdateChecks }, host.SetUpdateChecks)
			})
			v.row("shared-update-downloads", "自动下载并安装", "在后台下载新版本，下次打开时生效", func() {
				boundSwitch("shared-update-downloads-switch", "自动下载并安装", func() bool { return read().UpdateDownloads }, host.SetUpdateDownloads).
					Disabled(func() bool { return !read().UpdateChecks })
			})
			v.row("shared-version", version, "", func() {
				ui.Button("检查更新").Key("shared-check-updates").OnClick(host.CheckForUpdates)
			})
		})
	}, func() {
		v.group("关于", func() { v.row("shared-version", version, "", func() {}) })
	})
}

func (v preferenceRows) audio(host pluginapi.DesktopServices, prefs func() pluginapi.DesktopPreferences, apply func(func(*pluginapi.DesktopPreferences)), toggle func(string, string, func(*pluginapi.DesktopPreferences) *bool) ui.Element) {
	status := pluginapi.DecoderStatusView(host)
	v.group("高级音频与硬件解码", func() {
		v.row("hifi-mpv-toggle", "高级解码引擎 (MPV)", "基于 MPV 的发烧级解码引擎，支持 DSD (DSF/DFF)、APE、ALAC、AAC、Hi-Res FLAC 全格式直接硬件输出", func() {
			toggle("use-mpv", "高级解码引擎", func(p *pluginapi.DesktopPreferences) *bool { return &p.UseMPV }).
				Disabled(func() bool { return !status().Ready })
		})
		v.liveRow("hifi-mpv-status", "解码组件状态", func() string { return decoderDescription(status()) }, func() {
			ui.DynamicOn(func() [3]bool {
				st := status()
				return [3]bool{st.DeleteTask.Running(), st.Downloading, st.Downloaded}
			}, func(mode [3]bool) {
				switch {
				case mode[0]:
					ui.Button("删除组件").Key("mpv-dl").Disabled(true)
				case mode[1]:
					ui.Button("取消").Key("mpv-dl").OnClick(host.CancelDecoderDownload)
				case mode[2]:
					ui.Button("删除组件").Key("mpv-dl").OnClick(host.DeleteDecoder)
				default:
					ui.Button("下载组件").Key("mpv-dl").OnClick(host.StartDecoderDownload)
				}
			})
		})
		ui.Show(func() bool { return prefs().UseMPV && status().Ready }, func() {
			devices := ui.NewMemoFunc(func() []pluginapi.AudioDevice { return status().Devices }, slices.Equal)
			ui.Show(func() bool { return len(devices.Get()) > 0 }, func() {
				v.row("hifi-mpv-device", "音频输出设备", "独立选择音频路由设备 (如耳机、板载声卡或外置 USB DAC/耳放)", func() {
					labels := ui.NewMemoFunc(func() []string { return deviceLabels(devices.Get()) }, slices.Equal)
					current := func() string {
						for i, device := range devices.Get() {
							if device.Name == prefs().MPVAudioDevice {
								return labels.Get()[i]
							}
						}
						return "系统默认 (自动选择)"
					}
					selected := ui.NewSignal(current())
					ui.Watch(current, func(value, _ string) { selected.Set(value) })
					ui.Select(selected, labels.Get).Key("mpv-audio-device").Label("音频输出设备").Style(s.Width(240)).OnChange(func() {
						if i := slices.Index(labels.Get(), selected.Get()); i >= 0 {
							apply(func(p *pluginapi.DesktopPreferences) { p.MPVAudioDevice = devices.Get()[i].Name })
						}
					})
				})
			})
			v.row("hifi-mpv-exclusive", "独占音频输出 (Exclusive Mode)", "绕过系统音频混音器，提供无损 Bit-perfect 直通原音输出", func() {
				toggle("mpv-exclusive", "独占音频输出", func(p *pluginapi.DesktopPreferences) *bool { return &p.MPVExclusive })
			})
			v.row("hifi-mpv-gapless", "无缝切歌 (Gapless Playback)", "连续曲目切换时保持音频流连续，消除曲目间隙缓冲与爆音", func() {
				toggle("mpv-gapless", "无缝切歌", func(p *pluginapi.DesktopPreferences) *bool { return &p.MPVGapless })
			})
			v.row("hifi-mpv-eq-info", "图形均衡器 (ISO 10/15 段)", "基于专业音频滤镜的图形调音台，已整合至底部播控条右侧，可随时快捷唤出", func() {
				ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Icon(v.options.EqualizerIcon).Style(s.Width(14), s.Height(14), s.TextColor(s.Palette.TextMuted))
					ui.Text("播控条已启用快捷入口").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
				})
			})
		})
	})
}

func boundSwitch(key, label string, current func() bool, apply func(bool)) ui.Element {
	value := ui.NewSignal(current())
	ui.Watch(current, func(on, _ bool) { value.Set(on) })
	return ui.Switch(value, "").Key(key).Label(label).OnChange(func() { apply(value.Get()) })
}

func boundSelect(key, label string, width float32, labels []string, current func() string, apply func(string)) {
	value := ui.NewSignal(current())
	ui.Watch(current, func(next, _ string) { value.Set(next) })
	ui.Select(value, labels).Key(key).Label(label).Style(s.Width(width)).OnChange(func() { apply(value.Get()) })
}

func cacheUsage(used int64) string {
	switch {
	case used < 0:
		return "正在计算已用空间…"
	case used >= 1<<30:
		return fmt.Sprintf("已用 %.1f GB", float64(used)/(1<<30))
	default:
		return fmt.Sprintf("已用 %d MB", used>>20)
	}
}

func decoderDescription(st pluginapi.DecoderStatus) string {
	switch {
	case st.Downloading:
		return fmt.Sprintf("正在下载 libmpv (%s / %s)...", megabytes(st.Done), megabytes(st.Total))
	case st.DeleteTask.Running():
		return "正在删除解码组件…"
	case st.LatestTask().Message != "":
		return st.LatestTask().Message
	case st.Downloaded:
		return "组件已就绪 (独立组件已缓存)"
	case st.SystemPath != "":
		return "系统已安装 libmpv (" + filepath.Base(st.SystemPath) + ")，亦可下载独立组件"
	default:
		return "未下载组件，下载后即可开启高级解码引擎"
	}
}

func megabytes(n int64) string {
	if n >= 1<<30 {
		return fmt.Sprintf("%.2f GB", float64(n)/(1<<30))
	}
	return fmt.Sprintf("%d MB", n>>20)
}

func deviceLabels(devices []pluginapi.AudioDevice) []string {
	labels := make([]string, len(devices))
	counts := make(map[string]int)
	for i, device := range devices {
		label := device.Description
		if label == "" {
			label = device.Name
		}
		if device.Name == "auto" {
			label = "系统默认 (自动选择)"
		}
		labels[i] = label
		counts[label]++
	}
	for i, label := range labels {
		if devices[i].Name != "auto" && counts[label] > 1 {
			labels[i] = fmt.Sprintf("%s (%s)", label, devices[i].Name)
		}
	}
	return labels
}
