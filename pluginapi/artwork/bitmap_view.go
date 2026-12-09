package artwork

import (
	"time"

	"github.com/egoist/mygo/ui"
)

type artworkView struct {
	value      *ui.Signal[*CachedImage]
	url        string
	side       int
	generation uint64
	users      int
	player     bool
	backdrop   bool
}

// Visible follows the cover's layout and the window's visibility.
func Visible(element ui.Element) func() bool {
	inView := element.InView(ui.InViewOptions{})
	window := WindowVisible()
	return func() bool { return window() && inView.Get() }
}

// WindowVisible follows window hiding even when the window stops drawing.
func WindowVisible() func() bool {
	hidden := ui.Current().WindowHidden()
	return func() bool { return !hidden.Get() }
}

// WatchBitmap supplies a mounted image with only its own updates.
func (c *Cache) WatchBitmap(key, url string) func() *ui.Bitmap {
	return c.WatchBitmapVisible(key, url, 0, nil)
}

// WatchBitmapVisible loads the bitmap only while visible is true.
func (c *Cache) WatchBitmapVisible(key, url string, side int, visible func() bool) func() *ui.Bitmap {
	read := c.watchArtwork(key+"#bitmap", url, side, false, false, visible)
	return func() *ui.Bitmap {
		if art := read(); art != nil {
			return art.Bitmap()
		}
		return nil
	}
}

// WatchArtwork supplies a mounted player cover, its tint and optional backdrop.
func (c *Cache) WatchArtwork(key, url string, backdrop bool) func() *CachedImage {
	return c.WatchArtworkVisible(key, url, 0, backdrop, nil)
}

// WatchArtworkVisible follows a player cover and its derived artwork.
func (c *Cache) WatchArtworkVisible(key, url string, side int, backdrop bool, visible func() bool) func() *CachedImage {
	if backdrop {
		key += "#backdrop"
	}
	return c.watchArtwork(key, url, side, true, backdrop, visible)
}

func (c *Cache) watchArtwork(key, url string, side int, player, backdrop bool, visible func() bool) func() *CachedImage {
	if url == "" {
		return func() *CachedImage { return nil }
	}
	if visible == nil {
		return c.acquireView(key, url, side, player, backdrop).Get
	}
	current := ui.NewSignal[*ui.Signal[*CachedImage]](nil)
	ui.Watch(visible, func(shown, _ bool) {
		if shown {
			current.Set(c.acquireView(key, url, side, player, backdrop))
		} else {
			current.Set(nil)
		}
	})
	return func() *CachedImage {
		if image := current.Get(); image != nil {
			return image.Get()
		}
		return nil
	}
}

func (c *Cache) acquireView(key, url string, side int, player, backdrop bool) *ui.Signal[*CachedImage] {
	generation := c.artworkGeneration()
	view := c.artworkViews[key]
	if view != nil && view.generation != generation {
		c.releaseView(key, view, false)
		view = nil
	}
	if view == nil {
		cached := c.cached(key)
		c.takeIdle(key)
		if cached != nil && cached.Failed() && !cached.retryAt.After(c.now()) {
			c.drop(key)
			cached = nil
		}
		view = &artworkView{
			value: ui.NewSignal(cached), url: url, side: side, generation: generation,
			player: player, backdrop: backdrop,
		}
		c.artworkViews[key] = view
		if cached != nil {
			c.visibleBytes += cached.size
			c.scheduleMaintenance()
		}
	}
	view.users++
	ui.OnCleanup(func() {
		view.users--
		if view.users == 0 && c.artworkViews[key] == view {
			c.releaseView(key, view, true)
		}
	})
	c.fillArtworkViews(player)
	return view.value
}

func (c *Cache) releaseView(key string, view *artworkView, reuse bool) {
	delete(c.artworkViews, key)
	if job := c.busy[key]; job != nil && job.visible {
		job.cancel()
	}
	if art := view.value.Peek(); art != nil {
		c.visibleBytes -= art.size
		if reuse && c.art[key] == art {
			c.keepIdle(key, art, c.now())
		}
		if !reuse {
			c.drop(key)
		}
	}
	c.trimIdle(c.now(), false)
	c.scheduleMaintenance()
}

// Visible covers wait for workers without allocating a separate queue.
func (c *Cache) fillArtworkViews(player bool) {
	if !c.canStart(player) {
		return
	}
	generation := c.artworkGeneration()
	for key, view := range c.artworkViews {
		if view.player != player || view.value.Peek() != nil || view.generation != generation || c.busy[key] != nil {
			continue
		}
		c.start(artRequest{
			key: key, url: view.url, side: view.side, player: player, backdrop: view.backdrop,
			visible: true, generation: generation, seen: c.now(),
		})
		if !c.canStart(player) {
			return
		}
	}
}

const (
	idleCoverAge = 1500 * time.Millisecond
	idleCoverMax = 4 << 20
	coverRetry   = 10 * time.Second
)

func (c *Cache) keepIdle(key string, art *CachedImage, now time.Time) {
	c.idle[key] = now
	c.idleBytes += art.size
}

func (c *Cache) takeIdle(key string) {
	if _, ok := c.idle[key]; ok {
		delete(c.idle, key)
		c.idleBytes -= c.art[key].size
	}
}

func (c *Cache) drop(key string) {
	if art := c.art[key]; art != nil {
		c.takeIdle(key)
		delete(c.art, key)
		c.size -= art.size
	}
}

func (c *Cache) trimIdle(now time.Time, expire bool) {
	budget := min(idleCoverMax, c.visibleBytes/4)
	for key, left := range c.idle {
		if expire && !left.Add(idleCoverAge).After(now) {
			c.drop(key)
		}
	}
	for c.idleBytes > budget {
		var oldest string
		var earliest time.Time
		for key, left := range c.idle {
			if earliest.IsZero() || left.Before(earliest) {
				oldest, earliest = key, left
			}
		}
		c.drop(oldest)
	}
}

func (c *Cache) scheduleMaintenance() {
	var next time.Time
	consider := func(at time.Time) {
		if next.IsZero() || at.Before(next) {
			next = at
		}
	}
	for _, left := range c.idle {
		consider(left.Add(idleCoverAge))
	}
	for _, view := range c.artworkViews {
		if art := view.value.Peek(); art != nil && art.Failed() {
			consider(art.retryAt)
		}
	}
	if next.Equal(c.maintenanceAt) {
		return
	}
	if c.maintenance != nil {
		c.maintenance.Stop()
		c.maintenance = nil
	}
	c.maintenanceAt = next
	if !next.IsZero() {
		c.maintenance = time.AfterFunc(next.Sub(c.now()), func() {
			c.viewPost(func() {
				if c.maintenanceAt.Equal(next) {
					c.maintenanceAt = time.Time{}
					c.maintenance = nil
					c.maintain(c.now())
				}
			})
		})
	}
}

func (c *Cache) maintain(now time.Time) {
	c.trimIdle(now, true)
	for key, view := range c.artworkViews {
		if art := view.value.Peek(); art != nil && art.Failed() && !art.retryAt.After(now) {
			c.visibleBytes -= art.size
			c.drop(key)
			view.value.Set(nil)
		}
	}
	c.fillArtworkViews(true)
	c.fillArtworkViews(false)
	c.scheduleMaintenance()
}

// WatchThumbnail sizes a cover from its layout when it becomes visible.
// A resize never drops the bitmap that the element is already showing.
func (c *Cache) WatchThumbnail(anchor ui.Element, limit int, scale func() float32, request func(int) (key, url string)) func() *ui.Bitmap {
	size := anchor.Size()
	visible := Visible(anchor)
	zoom := ui.Current().Zoom
	current := ui.NewSignal[*ui.Signal[*CachedImage]](nil)
	ui.Watch(func() bool {
		if !visible() {
			return false
		}
		box := size.Get()
		return box.Width > 0 && box.Height > 0
	}, func(shown, _ bool) {
		if !shown {
			current.Set(nil)
			return
		}
		box := size.Peek()
		pixels := int(max(box.Width, box.Height)*max(1, scale())*zoom() + .99)
		// A few stable sizes share images across nearby layouts.
		side := limit
		for _, bucket := range [...]int{48, 64, 96, 120, 150, 180, 240, 300, 400, 500, 640, 800} {
			if pixels <= bucket {
				side = min(limit, bucket)
				break
			}
		}
		key, url := request(side)
		if url != "" {
			current.Set(c.acquireView(key+"#bitmap", url, side, false, false))
		}
	})
	return func() *ui.Bitmap {
		if reader := current.Get(); reader != nil {
			if art := reader.Get(); art != nil {
				return art.Bitmap()
			}
		}
		return nil
	}
}
