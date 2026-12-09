package artwork

import (
	"context"
	"image"
	"slices"
	"strings"
	"sync"
	"time"
	"weak"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/waygu-music-plugin/sdk/pluginapi/network"
)

// CachedImage is a cover, decoded and ready to draw, with what the player
// derives from it: its color, and a blurred copy to fill a backdrop.
type CachedImage struct {
	bmp      *ui.Bitmap
	backdrop *ui.Bitmap
	tint     s.Color // the cover's most vivid color
	failed   bool
	retryAt  time.Time
	used     time.Time // when it was last asked for
	size     int       // the bytes it keeps: its data, and the backdrop's pixels
}

// Cache loads covers on goroutines and keeps them under a budget that
// includes their compressed data and decoded pixel footprint. Its methods
// run on the main thread; post runs a function there.
type Cache struct {
	art map[string]*CachedImage
	// gone are the covers dropped, for as long as something else holds
	// them: Now Playing keeps the cover it shows, which comes back as it
	// was rather than loading again.
	gone                    map[string]weak.Pointer[CachedImage]
	busy                    map[string]*artJob
	waiting                 []artRequest
	workerOnce              sync.Once
	jobs                    chan func()
	post                    func(func())
	viewPost                func(func())
	now                     func() time.Time
	size                    int // the bytes the covers in art keep
	limit                   int
	fetch                   func() FetchArtwork
	generation              func() uint64
	listTrimmed             map[string]time.Time
	artworkViews            map[string]*artworkView
	idle                    map[string]time.Time
	idleBytes, visibleBytes int
	maintenance             *time.Timer
	maintenanceAt           time.Time
}

// Limit compressed covers and the work in flight, including bitmaps
// waiting for the main thread. Leave a slot for player artwork when the
// list fills its share.
const (
	artLimit   = 32 << 20
	artWorkers = 4
	artWaiting = 24
	artRecent  = 120 * time.Millisecond
	artDraw    = 5 * time.Millisecond
)

type artRequest struct {
	key, url         string
	side             int
	player, backdrop bool
	visible          bool
	generation       uint64
	seen             time.Time
}

type artJob struct {
	cancel  context.CancelFunc
	visible bool
}

// FetchArtwork fetches an image at the requested size when the provider supports it.
type FetchArtwork func(context.Context, string, int) ([]byte, error)

// NewCache takes the UI dispatcher and optionally a dispatcher which does not
// invalidate the whole host after a reactive cover changes.
func NewCache(post func(func()), reactivePost ...func(func())) *Cache {
	viewPost := post
	if len(reactivePost) > 0 {
		viewPost = reactivePost[0]
	}
	return &Cache{
		art: map[string]*CachedImage{}, gone: map[string]weak.Pointer[CachedImage]{},
		busy: map[string]*artJob{}, jobs: make(chan func(), artWorkers),
		post: post, viewPost: viewPost, now: time.Now, limit: artLimit, listTrimmed: map[string]time.Time{},
		artworkViews: map[string]*artworkView{}, idle: map[string]time.Time{},
	}
}

// TrimList drops cached list bitmaps belonging to prefix. Player artwork is
// kept so leaving a large library page does not interrupt playback.
func (c *Cache) TrimList(prefix string) int {
	if prefix == "" {
		return 0
	}
	now, freed := c.now(), 0
	c.listTrimmed[prefix] = now
	for key, a := range c.art {
		if !strings.HasPrefix(key, prefix) || !strings.HasSuffix(key, "#bitmap") || c.artworkViews[key] != nil {
			continue
		}
		if a.bmp != nil {
			a.bmp.ReleasePixels()
		}
		c.drop(key)
		freed += a.size
	}
	for key := range c.gone {
		if strings.HasPrefix(key, prefix) && strings.HasSuffix(key, "#bitmap") {
			delete(c.gone, key)
		}
	}
	c.waiting = slices.DeleteFunc(c.waiting, func(r artRequest) bool {
		return !r.player && strings.HasPrefix(r.key, prefix)
	})
	c.scheduleMaintenance()
	return freed
}

// add keeps a cover, and drops those asked for least recently once the
// covers take more than the limit, down to three quarters of it, so that
// it sorts them seldom. Those showing were asked for last, and stay.
func (c *Cache) add(key string, a *CachedImage) {
	c.drop(key)
	c.art[key] = a
	c.size += a.size
	if c.artworkViews[key] != nil || c.size-c.visibleBytes-c.idleBytes <= c.limit {
		return
	}
	for key, p := range c.gone {
		if p.Value() == nil {
			delete(c.gone, key)
		}
	}
	keys := make([]string, 0, len(c.art))
	for key := range c.art {
		if c.artworkViews[key] == nil {
			keys = append(keys, key)
		}
	}
	slices.SortFunc(keys, func(x, y string) int { return c.art[x].used.Compare(c.art[y].used) })
	for _, key := range keys {
		if c.size-c.visibleBytes-c.idleBytes <= c.limit*3/4 {
			break
		}
		a := c.art[key]
		_, idle := c.idle[key]
		c.drop(key)
		if !idle {
			c.gone[key] = weak.Make(a)
		}
	}
}

// Get returns player artwork with its tint and optional backdrop.
func (c *Cache) Get(cacheKey, url string, backdrop bool, sides ...int) *CachedImage {
	if backdrop {
		cacheKey += "#backdrop"
	}
	return c.get(cacheKey, url, true, backdrop, sides)
}

// GetBitmap returns list artwork without decoding it again for a tint.
func (c *Cache) GetBitmap(cacheKey, url string, sides ...int) *CachedImage {
	if url == "" {
		return nil
	}
	if a := c.cached(cacheKey); a != nil && !a.Failed() {
		return a
	}
	return c.get(cacheKey+"#bitmap", url, false, false, sides)
}

func (c *Cache) cached(key string) *CachedImage {
	if a := c.art[key]; a != nil {
		a.used = c.now()
		return a
	}
	if a := c.gone[key].Value(); a != nil {
		delete(c.gone, key)
		a.used = c.now()
		c.add(key, a)
		return a
	}
	return nil
}

func (c *Cache) get(key, url string, player, backdrop bool, sides []int) *CachedImage {
	if url == "" {
		return nil
	}
	if a := c.cached(key); a != nil {
		return a
	}
	if c.busy[key] != nil {
		return nil
	}
	var side int
	if len(sides) > 0 {
		side = sides[0]
	}
	r := artRequest{key: key, url: url, side: side, player: player, backdrop: backdrop, generation: c.artworkGeneration(), seen: c.now()}
	if len(c.waiting) == 0 && c.canStart(player) {
		c.start(r)
	} else {
		c.enqueue(r)
		c.startWaiting()
	}
	return nil
}

func (c *Cache) canStart(player bool) bool {
	return len(c.busy) < artWorkers-1 || player && len(c.busy) < artWorkers
}

// enqueue keeps one request per cover. A new list request cannot displace
// player artwork, and a full queue gives up its least recent cover.
func (c *Cache) enqueue(r artRequest) {
	oldest := -1
	for i, entry := range c.waiting {
		if entry.key == r.key {
			c.waiting[i] = r
			return
		}
		if entry.player && !r.player {
			continue
		}
		if oldest < 0 || entry.seen.Before(c.waiting[oldest].seen) {
			oldest = i
		}
	}
	if len(c.waiting) < artWaiting {
		c.waiting = append(c.waiting, r)
	} else if oldest >= 0 {
		c.waiting = append(slices.Delete(c.waiting, oldest, oldest+1), r)
	}
}

// startWaiting runs when a completion frees a slot, without waiting for
// another redraw. Use the latest requests first, in drawing order within
// a single burst.
func (c *Cache) startWaiting() {
	if len(c.waiting) == 0 || len(c.busy) >= artWorkers {
		return
	}
	now, gen := c.now(), c.artworkGeneration()
	c.waiting = slices.DeleteFunc(c.waiting, func(r artRequest) bool {
		return r.generation != gen || now.Sub(r.seen) > artRecent
	})
	for len(c.waiting) > 0 {
		var latest time.Time
		player := false
		for _, r := range c.waiting {
			if r.player && !player {
				player, latest = true, r.seen
			} else if r.player == player && r.seen.After(latest) {
				latest = r.seen
			}
		}
		if !c.canStart(player) {
			return
		}
		for i, r := range c.waiting {
			if r.player == player && latest.Sub(r.seen) <= artDraw {
				c.waiting = slices.Delete(c.waiting, i, i+1)
				c.start(r)
				break
			}
		}
	}
}

func (c *Cache) start(r artRequest) {
	key, url, player, backdrop := r.key, r.url, r.player, r.backdrop
	ctx, cancel := context.WithCancel(context.Background())
	c.busy[key] = &artJob{cancel: cancel, visible: r.visible}
	var fetch FetchArtwork
	if c.fetch != nil {
		fetch = c.fetch()
	}
	post := c.post
	if r.visible {
		post = c.viewPost
	}
	c.runJob(func() {
		bmp, img, size, err := loadSizedArt(ctx, url, r.side, fetch, player)
		var blurred *image.RGBA
		var tint s.Color
		if img != nil {
			tint = DominantColor(img)
			if backdrop {
				blurred = Blur(img)
			}
		}
		post(func() {
			delete(c.busy, key)
			defer cancel()
			defer func() {
				c.fillArtworkViews(true)
				c.fillArtworkViews(false)
				c.startWaiting()
			}()
			if ctx.Err() != nil || c.discardStaleArtwork(r.generation, bmp) {
				return
			}
			view := c.artworkViews[key]
			if view == nil && (r.visible || !player && c.listArtworkWasTrimmed(key, r.seen)) {
				if bmp != nil {
					bmp.ReleasePixels()
				}
				return
			}
			if err != nil {
				failed := &CachedImage{failed: true, used: c.now(), retryAt: c.now().Add(coverRetry), size: len(key) + 128}
				c.publish(key, view, failed)
				return
			}
			a := &CachedImage{bmp: bmp, tint: tint, used: c.now(), size: size + len(key) + 128}
			if blurred != nil {
				a.backdrop = ui.NewBitmap(blurred)
				a.size += len(blurred.Pix)
			}
			c.publish(key, view, a)
			// Shown by the frame post draws, the cover drops its pixels,
			// which its data decodes again if they are needed.
			if r.side <= 0 {
				time.AfterFunc(artRelease, func() { mygo.RunOnMain(bmp.ReleasePixels) })
			}
		})
	})
}

func (c *Cache) publish(key string, view *artworkView, art *CachedImage) {
	c.add(key, art)
	if view != nil {
		c.visibleBytes += art.size
		view.value.Set(art)
		if art.Failed() {
			c.scheduleMaintenance()
		}
	}
}

func (c *Cache) listArtworkWasTrimmed(key string, started time.Time) bool {
	for prefix, trimmed := range c.listTrimmed {
		if strings.HasPrefix(key, prefix) && started.Before(trimmed) {
			return true
		}
	}
	return false
}

func (c *Cache) runJob(job func()) {
	c.workerOnce.Do(func() {
		for range artWorkers {
			go c.work()
		}
	})
	c.jobs <- job
}

func (c *Cache) work() {
	for job := range c.jobs {
		job()
	}
}

// artRelease is how long a cover keeps its pixels once loaded: past the
// frame that first shows it, and the smaller copies it shows from there.
const artRelease = 750 * time.Millisecond

func loadArtWith(url string, fetch func(string) ([]byte, error), player bool) (*ui.Bitmap, image.Image, int, error) {
	return loadSizedArt(context.Background(), url, 0, func(_ context.Context, url string, _ int) ([]byte, error) {
		return fetch(url)
	}, player)
}

func loadSizedArt(ctx context.Context, url string, side int, fetch FetchArtwork, player bool) (*ui.Bitmap, image.Image, int, error) {
	if fetch == nil {
		fetch = func(ctx context.Context, url string, _ int) ([]byte, error) {
			return network.FetchContext(ctx, url)
		}
	}
	b, err := fetch(ctx, url, side)
	if err != nil {
		return nil, nil, 0, err
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, 0, err
	}
	if player {
		if side > 0 {
			bmp, err := ui.DecodeBitmapScaled(Still(b), side)
			if err != nil {
				return nil, nil, 0, err
			}
			img, err := Decode(b)
			return bmp, img, bitmapFootprint(bmp), err
		}
		bmp, img, err := DecodeBitmap(b)
		return bmp, img, cap(b) + bitmapFootprint(bmp), err
	}
	b = Still(b)
	if side > 0 {
		bmp, err := ui.DecodeBitmapScaled(b, side)
		return bmp, nil, bitmapFootprint(bmp), err
	}
	bmp, err := ui.DecodeBitmap(b)
	return bmp, nil, cap(b) + bitmapFootprint(bmp), err
}

// bitmapFootprint estimates the base pixels and the halved levels a renderer
// may keep. Compressed cover bytes alone undercount decoded images by orders
// of magnitude.
func bitmapFootprint(bmp *ui.Bitmap) int {
	if bmp == nil {
		return 0
	}
	w, h := bmp.Size()
	if w <= 0 || h <= 0 {
		return 0
	}
	base := int64(w) * int64(h) * 4
	// The mip chain is about one third of the full-size RGBA image.
	return int(base + base/3)
}

func (c *Cache) artworkGeneration() uint64 {
	if c.generation == nil {
		return 0
	}
	return c.generation()
}

func (c *Cache) discardStaleArtwork(gen uint64, bmp *ui.Bitmap) bool {
	if c.generation == nil || c.generation() == gen {
		return false
	}
	if bmp != nil {
		bmp.ReleasePixels()
	}
	return true
}

// SetFetcher captures a provider-specific fetcher for each new request.
// generation identifies the active provider when the result is applied.
func (c *Cache) SetFetcher(fetch func() func(string) ([]byte, error), generation func() uint64) {
	c.SetSizedFetcher(func() FetchArtwork {
		load := fetch()
		if load == nil {
			return nil
		}
		return func(_ context.Context, url string, _ int) ([]byte, error) { return load(url) }
	}, generation)
}

// SetSizedFetcher captures the provider for each request so workers can pass
// its requested size and cancel the download once no view needs it.
func (c *Cache) SetSizedFetcher(fetch func() FetchArtwork, generation func() uint64) {
	c.fetch, c.generation = fetch, generation
}

func (art *CachedImage) Bitmap() *ui.Bitmap  { return art.bmp }
func (art *CachedImage) Blurred() *ui.Bitmap { return art.backdrop }
func (art *CachedImage) Tint() s.Color       { return art.tint }
func (art *CachedImage) Failed() bool        { return art.failed }
