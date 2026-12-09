package artwork

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Scrolling keeps the same bitmap where any copy still shows, then expires the last copy without a new request.
func TestViewportKeepsSharedVisibleBitmap(t *testing.T) {
	c := NewCache(func(func()) {})
	now := time.Unix(1e9, 0)
	c.now = func() time.Time { return now }
	c.limit = 64
	seed := func(key string, size int) *ui.Bitmap {
		bmp := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 8, 8)))
		c.add(key+"#bitmap", &CachedImage{bmp: bmp, size: size, used: now})
		return bmp
	}
	cover := seed("artwork://instance/shared", 48)
	var first, second, other func() *ui.Bitmap
	view := ui.NewTester(func() {
		ui.ScrollView().Style(style.Height(95)).Children(func() {
			makeCover := func(key string) func() *ui.Bitmap {
				box := ui.Box().Style(style.Height(40), style.Width(60))
				return c.WatchThumbnail(box, 96, func() float32 { return 1 }, func(int) (string, string) { return key, key })
			}
			first = makeCover("artwork://instance/shared")
			second = makeCover("artwork://instance/shared")
			ui.Box().Style(style.Height(40))
			other = makeCover("artwork://instance/other")
			ui.Box().Style(style.Height(120))
		})
	}, 100, 95)
	defer view.Close()
	view.Frame()
	if first() != cover || second() != cover || other() != nil {
		t.Fatal("first viewport did not reuse the shared cover")
	}
	// Adding other artwork and trimming this provider cannot remove a bitmap on screen.
	seed("other-provider", 80)
	if art := c.art["artwork://instance/shared#bitmap"]; art == nil || art.Bitmap() != cover {
		t.Fatal("the cache evicted a visible cover")
	}
	c.limit = 4096
	otherCover := seed("artwork://instance/other", 256)
	view.Scroll(ui.Point{X: 30, Y: 30}, 0, 66)
	view.Frame()
	if first() != nil || second() != cover {
		t.Fatal("the cover visible in the second row lost its original bitmap")
	}
	view.Scroll(ui.Point{X: 30, Y: 30}, 0, 26)
	view.Frame()
	if second() != nil || other() != otherCover {
		t.Fatal("scroll did not release the old consumer while keeping the new one")
	}
	if c.idleBytes != 48 {
		t.Fatalf("short reuse cache has %d bytes, want 48", c.idleBytes)
	}
	now = now.Add(idleCoverAge)
	c.maintain(now)
	if c.idleBytes != 0 || other() != otherCover {
		t.Fatal("expiration retained offscreen bytes or touched a visible image")
	}
	c.TrimList("artwork://instance/")
	if other() != otherCover || c.art["artwork://instance/other#bitmap"] == nil {
		t.Fatal("provider trim dropped a still visible image")
	}
}

// A fast scroll cancels a started cover and a server that returns a large image still produces a small thumbnail.
func TestViewportCancelsDownloadAndBoundsDecode(t *testing.T) {
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 384, 384))); err != nil {
		t.Fatal(err)
	}
	type request struct {
		name string
		size int
	}
	requests := make(chan request, 4)
	posted := make(chan func(), 4)
	cancelled := make(chan struct{})
	c := NewCache(func(fn func()) { posted <- fn })
	c.SetSizedFetcher(func() FetchArtwork {
		return func(ctx context.Context, name string, side int) ([]byte, error) {
			requests <- request{name, side}
			if name == "first" {
				<-ctx.Done()
				close(cancelled)
				return nil, ctx.Err()
			}
			return data.Bytes(), nil
		}
	}, nil)
	var read func() *ui.Bitmap
	view := ui.NewTester(func() {
		ui.ScrollView().Style(style.Height(80)).Children(func() {
			for _, name := range []string{"first", "second"} {
				ui.Box().Style(style.Height(80)).Children(func() {
					box := ui.Box().Style(style.Height(40), style.Width(40))
					bmp := c.WatchThumbnail(box, 300, func() float32 { return 2 }, func(int) (string, string) { return name, name })
					if name == "second" {
						read = bmp
					}
				})
			}
		})
	}, 100, 80)
	defer view.Close()
	expect := func(want request) {
		t.Helper()
		select {
		case got := <-requests:
			if got != want {
				t.Fatalf("requested %+v, want %+v", got, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("never requested %+v", want)
		}
	}
	view.Frame()
	expect(request{"first", 96})
	view.Scroll(ui.Point{X: 30, Y: 30}, 0, 80)
	view.Frame()
	expect(request{"second", 96})
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("offscreen download kept running")
	}
	for range 2 {
		select {
		case publish := <-posted:
			publish()
		case <-time.After(2 * time.Second):
			t.Fatal("request did not finish")
		}
	}
	if got := read(); got == nil {
		t.Fatal("new visible cover did not load")
	} else if w, h := got.Size(); w != 96 || h != 96 {
		t.Fatalf("decoded %d x %d, want 96 x 96", w, h)
	}
	if c.art["first#bitmap"] != nil || c.busy["first#bitmap"] != nil {
		t.Fatal("cancelled cover left an entry")
	}
	if got := view.OwnedWrites(); len(got) != 0 {
		t.Fatalf("viewport watchers wrote during rendering: %v", got)
	}
}
