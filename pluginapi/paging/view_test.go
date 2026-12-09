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
