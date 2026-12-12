package view

import (
	"slices"
	"unicode/utf8"
)

// The file pane's tab strip (R82): one row, a tab per open file in the
// order they were opened. A tab is its name and, right of it, its close
// slot (a cross, or the unsaved dot). What does not fit scrolls behind two
// arrows, which give way first when even the current tab does not fit
// beside them; the current tab is always shown, cut in the middle when it
// must be.

// Tab is one tab of the strip.
type Tab struct {
	Name    string
	Unsaved bool // the dot in the close slot: unsaved or saving
}

// TabPlaced is a tab where LayoutTabs put it: its whole box, its name and
// its close slot. Of is its index in the strip.
type TabPlaced struct {
	Box, Name, Close Piece
	Of               int
}

// TabsLayout is the strip as laid out. First is the scroll as used: the
// first tab of the run shown, the current tab aside.
type TabsLayout struct {
	Tabs       []TabPlaced
	Prev, Next Arrow
	First      int
	Switch     bool // no room for two tabs: an arrow shows the tab before or after the current one
}

// UnsavedTabSign is the close slot's words of an unsaved tab; CloseTabSign
// of any other.
const (
	UnsavedTabSign = "●"
	CloseTabSign   = "×"
)

// LayoutTabs lays the strip out in width w with tabs[cur] shown. first is
// the scroll asked for (clamped). reveal moves the scroll the least that
// shows the current tab in the run; without it a current tab outside the
// run is shown at the end it is beyond. The current tab takes at most half
// the room between the arrows, and the run ends in a tab cut to what is
// left, so that every arrow press changes what is shown. A strip with no
// room for two cut tabs shows the current one alone, and its arrows
// switch (Switch). m measures a name.
func LayoutTabs(th *Theme, w float32, tabs []Tab, cur, first int, reveal bool, m func(string) float32) TabsLayout {
	sp := &th.Space
	var l TabsLayout
	n := len(tabs)
	if n == 0 || cur < 0 || cur >= n {
		return l
	}
	slot := func(i int) float32 {
		s := CloseTabSign
		if tabs[i].Unsaved {
			s = UnsavedTabSign
		}
		return max(sp.Check, m(s))
	}
	least := func(i int) float32 { return 2*sp.Pad + m("…") + sp.Gap + slot(i) }
	wide := func(i int) float32 { return sp.Pad + m(tabs[i].Name) + sp.Gap + slot(i) + sp.Pad }
	total := float32(0)
	for i := range n {
		total += wide(i)
	}
	arrow := sp.Check + sp.Unit
	left, right := float32(0), w
	if total > w && w-2*arrow >= least(cur) {
		left, right = arrow, w-arrow
	}
	room := right - left
	first = max(0, min(first, n-1))
	if total <= w {
		first = 0
	}
	type at struct {
		i int
		w float32
	}
	var shown []at
	most := float32(0) // the widest smallest tab: its sign may be wider than the cross
	for i := range n {
		most = max(most, least(i))
	}
	one := total > w && (left == 0 || room < 2*most)
	if one { // the current tab alone: the arrows show the one before or after it
		first = cur
		shown = []at{{cur, min(wide(cur), room)}}
	} else { // the current tab, and the others from the first'th of them, the last cut to what is left
		curW := min(wide(cur), max(least(cur), room/2))
		if total <= w {
			curW = wide(cur)
		}
		var others []int
		for i := range n {
			if i != cur {
				others = append(others, i)
			}
		}
		first = min(first, len(others)-1)
		if reveal {
			first = min(first, cur) // the others before the current tab, as many as there were
		}
		shown = []at{{cur, curW}}
		for k, left := first, room-curW; k < len(others) && left >= least(others[k]); k++ {
			tw := min(wide(others[k]), left)
			shown, left = append(shown, at{others[k], tw}), left-tw
		}
		slices.SortFunc(shown, func(a, b at) int { return a.i - b.i })
	}
	x := left
	for _, a := range shown {
		nameRoom := a.w - 2*sp.Pad - sp.Gap - slot(a.i)
		name := fit(x+sp.Pad, nameRoom, tabs[a.i].Name, false, func(t string, _, _ bool) float32 { return m(t) }, cutMiddle)
		if name.W == 0 && utf8.RuneCountInString(tabs[a.i].Name) > 0 {
			name = Piece{X: x + sp.Pad, W: max(0, nameRoom)} // not even "…": the tab still is
		}
		sx := x + a.w - sp.Pad - slot(a.i)
		l.Tabs = append(l.Tabs, TabPlaced{Box: Piece{X: x, W: a.w}, Name: name, Close: Piece{X: sx, W: slot(a.i)}, Of: a.i})
		x += a.w
	}
	if left > 0 {
		hidden := slices.ContainsFunc(shown, func(a at) bool { return a.w < wide(a.i) && a.i != cur })
		for i := range n {
			hidden = hidden || !slices.ContainsFunc(shown, func(a at) bool { return a.i == i })
		}
		l.Prev = Arrow{Piece{X: 0, W: arrow}, first > 0}
		l.Next = Arrow{Piece{X: w - arrow, W: arrow}, hidden && first < n-2} // first is of the n-1 others
		if l.Switch = one; one {
			l.Prev.On, l.Next.On = cur > 0, cur < n-1
		}
	}
	l.First = first
	return l
}
