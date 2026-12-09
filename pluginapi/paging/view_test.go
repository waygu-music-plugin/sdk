package paging

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// Loading the next page replaces only its skeletons, so already visible cards keep their local state.
func TestWatchPageKeepsUnrelatedRows(t *testing.T) {
	pager := New[int](2, 0, nil, nil)
	pager.Land(0, []int{27, 42}, 4)

	mounts := [2]int{}
	values := [2]int{}
	sizeMounts := 0
	tt := ui.NewTester(func() {
		ui.DynamicOn(pager.ViewStatus, func(status ViewStatus) {
			sizeMounts++
			for page := range status.Total / 2 {
				index := 2 * page
				updated := pager.WatchPage(index)
				ui.DynamicOn(updated, func(uint64) {
					mounts[page]++
					if item := pager.Peek(index); item != nil {
						values[page] = *item
					}
				})
			}
		})
	}, 300, 120)
	defer tt.Close()
	tt.Frame()
	pager.Land(1, []int{55, 71}, 4)
	tt.Frame()

	if values != [2]int{27, 55} || mounts != [2]int{1, 2} || sizeMounts != 1 {
		t.Fatalf("values = %v, row mounts = %v, list mounts = %d", values, mounts, sizeMounts)
	}
}

// Idle pruning frees old page data without unloading an observed row or changing scroll geometry.
func TestPagerPrunesUnobservedPages(t *testing.T) {
	pager := New[int](1, 0, nil, nil)
	for pg := range 25 {
		pager.Land(pg, []int{pg + 100}, 25)
	}
	at := ui.NewSignal(8)
	tt := ui.NewTester(func() {
		ui.DynamicOn(at.Get, func(index int) {
			if index >= 0 {
				pager.WatchPage(index)
			}
		})
	}, 300, 120)
	defer tt.Close()
	tt.Frame()
	at.Set(19)
	tt.Frame()
	tt.Advance(pageIdleTime)
	if item := pager.Peek(19); item == nil || *item != 119 {
		t.Fatalf("mounted item was removed: %v", item)
	}
	if pager.Peek(8) != nil || pager.Len() != 25 {
		t.Fatalf("old page or scroll geometry: item=%v total=%d", pager.Peek(8), pager.Len())
	}
	at.Set(-1)
	tt.Frame()
	tt.Advance(pageIdleTime)
	if pager.Peek(19) != nil || pager.Peek(0) == nil {
		t.Fatalf("closing the view did not release its idle pages")
	}
}
