package paging

import "github.com/egoist/mygo/ui"

// ViewStatus is the information needed to choose a loading, empty or
// populated view. Total is negative until the first response arrives.
type ViewStatus struct {
	Total  int
	Failed bool
}

type pagerView struct {
	status *ui.Signal[ViewStatus]
	pages  map[int]*pageView
}

type pageView struct {
	revision *ui.Signal[uint64]
	users    int
}

func (p *Pager[T]) viewStatus() ViewStatus {
	return ViewStatus{Total: p.Total(), Failed: p.FailedAt(0)}
}

func (p *Pager[T]) ensureView() *pagerView {
	if p.view == nil {
		p.view = &pagerView{
			status: ui.NewSignal(p.viewStatus()),
			pages:  make(map[int]*pageView),
		}
	}
	return p.view
}

// ViewStatus follows the list length and first page error without following
// the subsequent page loads.
func (p *Pager[T]) ViewStatus() ViewStatus { return p.ensureView().status.Get() }

// WatchPage requests the page containing i and follows its revision until
// the row being built goes. Use Peek to read the item once that page lands.
func (p *Pager[T]) WatchPage(i int) func() uint64 {
	page := i / p.size
	pages := p.ensureView().pages
	v := pages[page]
	if v == nil {
		v = &pageView{revision: ui.NewSignal(uint64(0))}
		pages[page] = v
	}
	v.users++
	ui.OnCleanup(func() {
		v.users--
		if v.users == 0 {
			delete(pages, page)
		}
	})
	p.want(page)
	return v.revision.Get
}

func (p *Pager[T]) changed(page int) {
	if p.view == nil {
		return
	}
	p.view.status.Set(p.viewStatus())
	if v := p.view.pages[page]; v != nil {
		v.revision.Set(v.revision.Peek() + 1)
	}
}

func (p *Pager[T]) changedAll() {
	if p.view == nil {
		return
	}
	p.view.status.Set(p.viewStatus())
	for _, v := range p.view.pages {
		v.revision.Set(v.revision.Peek() + 1)
	}
}

// Revisit pages whose visible rows first asked when all slots were busy.
func (p *Pager[T]) loadVisible() {
	if p.view != nil {
		for page := range p.view.pages {
			p.load(page)
		}
	}
}
