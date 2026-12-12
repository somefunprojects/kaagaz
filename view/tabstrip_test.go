package view

import (
	"fmt"
	"testing"
	"unicode/utf8"
)

// R82: the current tab is always in the strip, inside it, at every size
// and width; the arrows show only when something is hidden.
func TestLayoutTabsCurrentAlwaysShown(t *testing.T) {
	m := func(s string) float32 { return 8 * float32(utf8.RuneCountInString(s)) }
	for _, size := range []float32{10, 14, 24, 32} {
		th := Theme{Code: Theme{}.Code}
		th.Code.Size = size
		th = th.Resolve()
		var tabs []Tab
		for i := range 9 {
			tabs = append(tabs, Tab{Name: fmt.Sprintf("name_%d_long_file.go", i), Unsaved: i%3 == 0})
		}
		for _, w := range []float32{40, 120, 320, 640, 1600, 4000} {
			for cur := range tabs {
				for first := -1; first <= len(tabs); first++ {
					for _, reveal := range []bool{false, true} {
						l := LayoutTabs(&th, w, tabs, cur, first, reveal, m)
						shown := false
						for _, p := range l.Tabs {
							shown = shown || p.Of == cur
							if p.Box.X < 0 || p.Box.X+p.Box.W > w+0.01 {
								t.Fatalf("size %v w %v: tab %d past the strip: %+v", size, w, p.Of, p)
							}
						}
						if !shown {
							t.Fatalf("size %v w %v cur %d first %d reveal %v: current tab not shown: %+v", size, w, cur, first, reveal, l)
						}
						for _, a := range []struct {
							on   bool
							step int
						}{{l.Prev.On, -1}, {l.Next.On, 1}} {
							next := LayoutTabs(&th, w, tabs, cur, l.First+a.step, false, m)
							if l.Switch { // the arrow shows the tab beside the current one
								next = LayoutTabs(&th, w, tabs, cur+a.step, l.First, true, m)
							}
							if a.on && fmt.Sprint(next.Tabs) == fmt.Sprint(l.Tabs) {
								t.Fatalf("size %v w %v cur %d: an arrow on that changes nothing: %+v", size, w, cur, l)
							}
						}
						if reveal && l.Prev.W > 0 && l.Tabs[0].Of != cur && l.First > cur {
							t.Fatalf("reveal left the current tab out of the run: %+v", l)
						}
					}
				}
			}
		}
	}
}

// All tabs that fit are shown without arrows, in their order.
func TestLayoutTabsAllFit(t *testing.T) {
	th := Theme{}.Resolve()
	m := func(s string) float32 { return 8 * float32(utf8.RuneCountInString(s)) }
	l := LayoutTabs(&th, 2000, []Tab{{Name: "a.go"}, {Name: "b.go", Unsaved: true}, {Name: "c.go"}}, 1, 2, false, m)
	if len(l.Tabs) != 3 || l.Prev.W != 0 || l.First != 0 {
		t.Fatalf("%+v", l)
	}
	for i, p := range l.Tabs {
		if p.Of != i || p.Name.Text == "" || p.Close.X <= p.Name.X {
			t.Fatalf("tab %d: %+v", i, p)
		}
	}
}
