package artwork

import "github.com/egoist/mygo"

// TrackDisplayScale updates the thumbnail scale when the main window changes display.
func TrackDisplayScale(window *mygo.Window, scale *float32) {
	update := func() {
		*scale = max(1, float32(mygo.Screen.DisplayMatching(window.Bounds()).ScaleFactor))
	}
	update()
	window.OnMove(update)
	window.OnResize(update)
	window.OnShow(update)
}
