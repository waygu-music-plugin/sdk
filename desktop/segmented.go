package desktop

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Segmented mounts the compact segmented control shared by provider settings.
func Segmented(selected *ui.Signal[int], labels ...string) ui.Element {
	const height, inset, radius = 24, 2, 6
	width := float32(0)
	for _, label := range labels {
		width = max(width, ui.ShapeText(label, s.FontSize(13), 0).Width+26)
	}
	dark := ui.Current().Theme().Dark
	track, capsule, divider := s.RGBA(0, 0, 0, .06), s.RGB(255, 255, 255), s.RGBA(0, 0, 0, .13)
	if dark {
		track, capsule, divider = s.RGBA(255, 255, 255, .08), s.RGBA(255, 255, 255, .24), s.RGBA(255, 255, 255, .13)
	}
	parts := ui.SegmentedBase(selected)
	position := ui.AnimateTo(func() float32 { return float32(selected.Get()) }, ui.Animation{
		Spring: ui.SpringOptions{Duration: 280 * time.Millisecond, Bounce: .08},
	})
	group := parts.Group.Style(s.Height(height), s.Padding(inset), s.Radius(radius), s.Background(track))
	ui.Watch(position.Get, func(float32, float32) { group.Repaint() })
	group.Draw(func(p *ui.Painter, r ui.Rect) {
		at := position.Get()
		for i := 1; i < len(labels); i++ {
			if d := float32(i) - at; d > -1 && d < 2 {
				continue
			}
			x := r.X + inset + float32(i)*width
			p.Fill(ui.Rect{X: x - .5, Y: r.Y + 6, W: 1, H: r.H - 12}, divider, 0)
		}
		pill := ui.Rect{X: r.X + inset + at*width, Y: r.Y + inset, W: width, H: r.H - 2*inset}
		if !dark {
			p.Shadow(pill, radius-1, 0, .5, 1, 0, s.RGBA(0, 0, 0, .2))
			p.Shadow(pill, radius-1, 0, 1, 3, 0, s.RGBA(0, 0, 0, .06))
		}
		p.Fill(pill, capsule, radius-1)
	}).Children(func() {
		for i, label := range labels {
			parts.Segment().Style(
				s.Width(width), s.Height(height-2*inset), s.Align(s.Center), s.Justify(s.Center), s.Radius(radius-1),
				s.Dynamic(func() s.Attr {
					if selected.Get() == i {
						return s.Pressed(s.Background(s.Transparent))
					}
					return s.Pressed(s.Background(divider))
				}),
			).Children(func() {
				ui.Text(label).Style(s.FontSize(13), s.TextColor(s.Palette.Text), s.SingleLine(true))
			})
		}
	})
	return group
}
