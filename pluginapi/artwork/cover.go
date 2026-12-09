package artwork

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// CoverFade fades artwork that arrives after mount, and shows cached
// artwork immediately so remounting a row does not flash its placeholder.
func CoverFade(bitmap func() *ui.Bitmap) *ui.Animated {
	return ui.AnimateTo(func() float32 {
		if bitmap() == nil {
			return 0
		}
		return 1
	}, ui.Animation{Duration: 320 * time.Millisecond})
}

// CoverImage draws artwork over its placeholder, updating only the image
// and its opacity when the bitmap arrives.
func CoverImage(bitmap func() *ui.Bitmap, radius float32, fade *ui.Animated) {
	ui.Image(func() ui.ImageSource {
		if bmp := bitmap(); bmp != nil {
			return bmp
		}
		return nil
	}).Fit(ui.Cover).Style(s.Position(s.Absolute), s.Top(0), s.Left(0),
		s.Right(0), s.Bottom(0), s.Radius(radius), s.Opacity(fade.Get))
}
