package artwork

import (
	"fmt"
	"image"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Once the covers take more than the limit, those asked for least
// recently go, so that a long session does not keep every cover it
// showed; one asked for again stays, however long ago it loaded.
func TestArtCacheDropsLeastRecentCovers(t *testing.T) {
	now := time.Unix(1e9, 0)
	c := NewCache(func(func()) {})
	c.now, c.limit = func() time.Time { return now }, 100
	for _, key := range []string{"first", "second", "third"} {
		c.add(key, &CachedImage{used: now, size: 30})
		now = now.Add(time.Minute)
	}
	c.Get("first", "first", false)
	c.add("fourth", &CachedImage{used: now, size: 30})
	if _, ok := c.art["second"]; ok {
		t.Error("kept the cover asked for least recently over the limit")
	}
	for _, key := range []string{"first", "fourth"} {
		if _, ok := c.art[key]; !ok {
			t.Errorf("dropped %q, asked for last", key)
		}
	}
}

// Covers stay under the limit however long since they showed. They went
// after 5 minutes not asked for: going back to a page after a while on
// others, or to the window after a while away, loaded them again.
func TestArtCacheKeepsCoversUnderLimit(t *testing.T) {
	now := time.Unix(1e9, 0)
	c := NewCache(func(func()) {})
	c.now = func() time.Time { return now }
	page := &CachedImage{used: now, size: 100 << 10}
	c.add("page", page)
	for range 60 {
		now = now.Add(time.Minute)
		c.Get("other", "other", false)
	}
	if c.Get("page", "page", false) != page {
		t.Error("dropped a cover not asked for in an hour, under the limit")
	}
}

// A cover dropped while something still holds it comes back as it was.
// It loaded again: Now Playing's cover went while other pages showed,
// though Now Playing still held it, and flashed in once it opened again.
func TestArtCacheKeepsHeldCovers(t *testing.T) {
	now := time.Unix(1e9, 0)
	c := NewCache(func(func()) {})
	c.now, c.limit = func() time.Time { return now }, 60
	held := &CachedImage{used: now, size: 30}
	c.add("now playing", held)
	for _, key := range []string{"other", "another"} {
		now = now.Add(time.Minute)
		c.add(key, &CachedImage{used: now, size: 30})
	}
	if _, ok := c.art["now playing"]; ok {
		t.Fatal("kept a cover over the limit")
	}
	if got := c.Get("now playing", "now playing", false); got != held {
		t.Error("loaded again a cover something still held")
	}
	runtime.KeepAlive(held)
}

// Cache accounting includes decoded pixels so many small compressed covers cannot bypass its memory limit.
func TestBitmapFootprintIncludesDecodedPixelsAndMipLevels(t *testing.T) {
	const side = 300
	bmp := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, side, side)))
	got := bitmapFootprint(bmp)
	want := side*side*4 + side*side*4/3
	if got != want {
		t.Fatalf("bitmap footprint = %d, want %d", got, want)
	}
}

// Leaving a large card page drops list bitmaps for that provider but keeps player artwork.
func TestArtCacheTrimsOnlyProviderListBitmaps(t *testing.T) {
	c := NewCache(func(func()) {})
	prefix := "artwork://fnmusic/"
	c.add(prefix+"cover-a#bitmap", &CachedImage{used: time.Now(), size: 100})
	c.add(prefix+"cover-b#bitmap", &CachedImage{used: time.Now(), size: 200})
	c.add(prefix+"player", &CachedImage{used: time.Now(), size: 300})
	c.add("artwork://other/cover#bitmap", &CachedImage{used: time.Now(), size: 400})

	if got := c.TrimList(prefix); got != 300 {
		t.Fatalf("trimmed %d bytes, want 300", got)
	}
	for _, key := range []string{prefix + "player", "artwork://other/cover#bitmap"} {
		if _, ok := c.art[key]; !ok {
			t.Errorf("trim removed artwork that should stay: %q", key)
		}
	}
	for _, key := range []string{prefix + "cover-a#bitmap", prefix + "cover-b#bitmap"} {
		if _, ok := c.art[key]; ok {
			t.Errorf("trim kept list artwork: %q", key)
		}
	}
	if c.size != 700 {
		t.Errorf("cached size = %d, want 700", c.size)
	}
}

// A cover already downloading when its page leaves cannot refill the cache afterward.
func TestArtCacheDoesNotKeepLateListArtworkAfterTrim(t *testing.T) {
	b, err := os.ReadFile("testdata/animated.webp")
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	posted := make(chan func(), 1)
	c := NewCache(func(fn func()) { posted <- fn })
	now := time.Unix(1e9, 0)
	c.now = func() time.Time { return now }
	c.SetFetcher(func() func(string) ([]byte, error) {
		return func(string) ([]byte, error) {
			started <- struct{}{}
			<-release
			return b, nil
		}
	}, nil)
	c.GetBitmap("artwork://fnmusic/cover", "cover")
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("cover fetch did not start")
	}
	now = now.Add(time.Millisecond)
	c.TrimList("artwork://fnmusic/")
	close(release)
	select {
	case fn := <-posted:
		fn()
	case <-time.After(2 * time.Second):
		t.Fatal("cover completion was not posted")
	}
	if _, ok := c.art["artwork://fnmusic/cover#bitmap"]; ok {
		t.Fatal("late cover completion repopulated the cache")
	}
}

// Configured artwork fetchers handle platform-private cover URLs before decoding.
func TestLoadArtWithPlatformFetcher(t *testing.T) {
	b, err := os.ReadFile("testdata/animated.webp")
	if err != nil {
		t.Fatal(err)
	}
	called := ""
	_, img, _, err := loadArtWith("service://cover/abc", func(url string) ([]byte, error) { called = url; return b, nil }, true)
	if err != nil {
		t.Fatal(err)
	}
	if called != "service://cover/abc" || img.Bounds().Dx() != 24 {
		t.Fatalf("fetch=%q image=%v", called, img.Bounds())
	}
}

// A busy loader skips old scroll requests and starts the latest cover without another draw.
func TestArtCacheRetriesOnlyRequestedCovers(t *testing.T) {
	b, err := os.ReadFile("testdata/animated.webp")
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan string, 160)
	release := make(chan struct{})
	posted := make(chan func(), 160)
	c := NewCache(func(fn func()) { posted <- fn })
	now := time.Unix(1e9, 0)
	c.now = func() time.Time { return now }
	c.SetFetcher(func() func(string) ([]byte, error) {
		return func(url string) ([]byte, error) {
			started <- url
			<-release
			return b, nil
		}
	}, nil)
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	for i := range 120 {
		key := fmt.Sprintf("offscreen-%d", i)
		c.GetBitmap(key, key)
	}
	c.Get("playing", "playing", true)
	for range artWorkers - 1 {
		c.Get("playing", "playing", true)
	}
	inFlight := make(map[string]bool)
	for range artWorkers {
		select {
		case key := <-started:
			inFlight[key] = true
		case <-time.After(2 * time.Second):
			t.Fatal("playing artwork waited for the list")
		}
	}
	if len(inFlight) != artWorkers || !inFlight["playing"] {
		t.Fatalf("in flight = %v", inFlight)
	}
	now = now.Add(artRecent + time.Millisecond)
	c.GetBitmap("current", "current")
	close(release)
	for range artWorkers {
		(<-posted)()
	}
	select {
	case key := <-started:
		if key != "current" {
			t.Fatalf("dispatched an outdated or repeated cover: %q", key)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the current cover never started")
	}
	(<-posted)()
	if a := c.GetBitmap("current", "current"); a == nil || a.Bitmap() == nil {
		t.Fatal("the current cover never appeared")
	}
	if a := c.Get("playing", "playing", true); a == nil || a.Blurred() == nil {
		t.Fatal("the player backdrop never appeared")
	}
}

// A cover response from the previous platform is discarded after a platform switch.
func TestArtCacheDropsLatePlatformResponse(t *testing.T) {
	b, err := os.ReadFile("testdata/animated.webp")
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	release := make(chan struct{})
	posted := make(chan func(), 1)
	generation := uint64(1)
	c := NewCache(func(fn func()) { posted <- fn })
	c.generation = func() uint64 { return generation }
	c.SetFetcher(func() func(string) ([]byte, error) {
		return func(string) ([]byte, error) {
			close(started)
			<-release
			return b, nil
		}
	}, c.generation)
	c.Get("service://cover/old", "service://cover/old", false)
	<-started
	generation = 2
	close(release)
	postedFn := <-posted
	postedFn()
	if _, ok := c.art["service://cover/old"]; ok {
		t.Fatal("late cover response populated the new platform cache")
	}
}

// A scrolled-away cover cannot refill the cache, and a visible cover loads without remounting its row.
func TestWatchBitmapStopsOffscreenRequests(t *testing.T) {
	data, err := os.ReadFile("testdata/animated.webp")
	if err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	defer close(release)
	posted := make(chan func(), 4)
	started := make(chan string, 4)
	c := NewCache(func(fn func()) { posted <- fn })
	c.SetFetcher(func() func(string) ([]byte, error) {
		return func(url string) ([]byte, error) {
			started <- url
			<-release
			return data, nil
		}
	}, nil)

	initial := ui.NewSignal(true)
	drawn := map[string]*ui.Bitmap{}
	mounted := map[string]int{}
	show := func(key string) {
		mounted[key]++
		bitmap := c.WatchBitmap(key, key)
		ui.Watch(bitmap, func(value, _ *ui.Bitmap) { drawn[key] = value })
		ui.Text(key)
	}
	tt := ui.NewTester(func() {
		ui.Show(initial, func() {
			show("first")
			show("second")
			show("third")
			show("never started")
		}, func() { show("visible") })
	}, 300, 120)
	defer tt.Close()
	tt.Frame()
	for range 3 {
		select {
		case key := <-started:
			if key == "never started" {
				t.Fatal("a fourth list cover used the playback worker")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("initial covers did not start")
		}
	}

	initial.Set(false)
	tt.Frame()
	for range 3 {
		release <- struct{}{}
	}
	for range 3 {
		select {
		case complete := <-posted:
			complete()
		case <-time.After(2 * time.Second):
			t.Fatal("old covers did not complete")
		}
	}
	if len(c.art) != 0 {
		t.Fatal("an offscreen cover repopulated the cache")
	}
	select {
	case key := <-started:
		if key != "visible" {
			t.Fatalf("started %q after scrolling away, want visible cover", key)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("visible request stalled after scrolling")
	}

	release <- struct{}{}
	select {
	case complete := <-posted:
		complete()
	case <-time.After(2 * time.Second):
		t.Fatal("visible cover did not complete")
	}
	tt.Frame()
	if drawn["visible"] == nil || mounted["visible"] != 1 {
		t.Fatalf("visible cover = %v, row mounts = %d", drawn["visible"], mounted["visible"])
	}
}
