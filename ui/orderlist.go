package ui

import (
	"slices"
	"strconv"
	"strings"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/mbuf"
	"github.com/somefunprojects/kaagaz/view"
)

// ---------------------------------------------------------------- agent order list
//
// Shows the review's agent order (agentOrder, orderWalk) in the existing
// results list with groups (results.go, "Results lists: groups and folds"),
// as one group named "Order". Holds no state beyond w.rv.agent, w.rv.agentWalk
// and w.rv.agentAt: every row is derived from them, clicking a stop jumps
// through landPlace (exact same caret, scroll, unfold and highlight as
// CmdCallNext / callStep), and moving agentAt updates the touched row(s)
// via mbuf.MB.SetHead.

const (
	byOrder          = "order"
	orderTitle       = "Order"
	orderGroupKey    = "group|Order"
	orderLeftoverKey = "order|leftover"
	orderEmptyKey    = "order|empty"
	actOrderStop     = "order.stop:"
	actOrderLeftover = "order.leftover"
)

func orderStopKey(k int) string { return "order|s" + strconv.Itoa(k) }

// orderKeyFor maps a walk place id (w.rv.agentAt) to its results entry key.
func orderKeyFor(spec *agentOrder, at string) string {
	if spec == nil || at == "" {
		return ""
	}
	if strings.HasPrefix(at, "s") {
		if k, err := strconv.Atoi(at[1:]); err == nil && k >= 0 && k < len(spec.stops) {
			return orderStopKey(k)
		}
		return ""
	}
	return orderLeftoverKey
}

// orderEntries builds the multibuffer entries for the Order results tab:
// one "Order" group heading, one row per stop in spec order (marking the
// current stop and stops dropped by a reload), and one last "Leftovers" row
// with the count of uncovered changes when any exist.
func orderEntries(spec *agentOrder, wk *orderWalk, curAt string) []mbuf.Entry {
	if spec == nil || wk == nil {
		return []mbuf.Entry{
			{Key: orderGroupKey, Rank: 1, Head: &view.HeadRow{Kind: view.HeadLane, Cells: []view.HeadCell{
				{Role: view.CellTitle, Text: orderTitle},
				{Role: view.CellDim, Text: "· none"},
			}}},
			{Key: orderEmptyKey, Head: &view.HeadRow{Kind: view.HeadNotice, Cells: []view.HeadCell{
				{Role: view.CellDim, Text: "No review order"},
			}}},
		}
	}
	summary := "· " + plural(len(spec.stops), "stop")
	if spec.title != "" {
		summary = "· " + display.SafeLine(spec.title) + " " + summary
	}
	if wk.dropped > 0 {
		summary += ", " + strconv.Itoa(wk.dropped) + " dropped"
	}
	left := len(wk.places) - wk.nstops
	capN := 1 + len(spec.stops)
	if left > 0 {
		capN++
	}
	es := make([]mbuf.Entry, 0, capN)
	es = append(es, mbuf.Entry{Key: orderGroupKey, Rank: 1, Head: &view.HeadRow{Kind: view.HeadLane, Cells: []view.HeadCell{
		{Role: view.CellTitle, Text: orderTitle},
		{Role: view.CellDim, Text: summary},
	}}})
	for k, s := range spec.stops {
		id := "s" + strconv.Itoa(k)
		_, bound := wk.at[id]
		es = append(es, mbuf.Entry{
			Key:  orderStopKey(k),
			Head: orderStopRow(k, s, bound, bound && curAt == id),
		})
	}
	if left > 0 {
		es = append(es, mbuf.Entry{
			Key:  orderLeftoverKey,
			Head: orderLeftoverRow(wk, curAt),
		})
	}
	return es
}

// orderStopRow builds one stop's header row: current marker + number, place
// (file:line, base:file:line for removed lines), dropped/context tag, and the
// first line of the stop's note. Dropped stops are dim and non-clickable.
func orderStopRow(k int, s orderStop, bound, cur bool) *view.HeadRow {
	action := ""
	if bound {
		action = actOrderStop + strconv.Itoa(k)
	}
	num := strconv.Itoa(k + 1)
	numCell := view.HeadCell{Role: view.CellDim, Text: num, Action: action}
	if cur {
		numCell = view.HeadCell{Role: view.CellText, Text: "▸ " + num, Action: action}
	}
	cells := make([]view.HeadCell, 0, 4)
	cells = append(cells, numCell, view.HeadCell{Role: view.CellPlace, Text: display.SafeLine(s.cite()), Action: action})
	switch {
	case !bound:
		cells = append(cells, view.HeadCell{Role: view.CellDim, Text: "dropped"})
	case s.context:
		cells = append(cells, view.HeadCell{Role: view.CellDim, Text: "context", Action: action})
	}
	if note := strings.TrimSpace(firstLine(s.note)); note != "" {
		cells = append(cells, view.HeadCell{Role: view.CellText, Text: display.SafeLine(note), Action: action})
	}
	return &view.HeadRow{Kind: view.HeadItem, Reviewed: !bound, Cells: cells}
}

// orderLeftoverRow builds the single last row for uncovered changes.
func orderLeftoverRow(wk *orderWalk, curAt string) *view.HeadRow {
	left := len(wk.places) - wk.nstops
	cur := false
	if k, ok := wk.at[curAt]; ok && k >= wk.nstops {
		cur = true
	}
	label := "Leftovers"
	if cur {
		label = "▸ Leftovers"
	}
	return &view.HeadRow{Kind: view.HeadItem, Cells: []view.HeadCell{
		{Role: view.CellText, Text: label, Action: actOrderLeftover},
		{Role: view.CellDim, Text: plural(left, "change"), Action: actOrderLeftover},
	}}
}

// orderPane returns the open Order results tab's mbPane, or nil.
func (w *Workspace) orderPane() *mbPane {
	for _, p := range w.results() {
		if p.by == byOrder {
			return p
		}
	}
	return nil
}

// orderShown reports whether the Order results tab is currently visible on
// either side.
func (w *Workspace) orderShown() bool {
	for p := range w.sides {
		if v := w.sides[p].cur; v != nil && v.kind == kindResults && v.res.by == byOrder && visible(w.lay.body[p]) {
			return true
		}
	}
	return false
}

// orderButton is the Review header's "Order" cap while an order is set and
// the Order list is not already visible on screen.
func (w *Workspace) orderButton() string {
	if w.rv.agent == nil || w.rv.agentWalk == nil || w.orderShown() {
		return ""
	}
	return orderTitle
}

// onOrderButton reports whether p is on a Review header's Order button as the
// last frame painted it.
func (w *Workspace) onOrderButton(p port.Point) bool { return w.onReviewCap(&w.lay.orderBtn, p) }

// openOrderList opens or focuses the Order results tab for the active agent
// order. Invoked from the Review pane it opens on the other side so the list
// and the review can sit side by side.
func (w *Workspace) openOrderList(h port.Host) bool {
	if w.rv.agent == nil {
		w.say("No review order")
		return true
	}
	if w.rv.agentWalk == nil {
		w.say("Review order building…")
		return true
	}
	es := orderEntries(w.rv.agent, w.rv.agentWalk, w.rv.agentAt)
	p := w.openEntries(h, byOrder, orderTitle, nil, es, 0, false, false)
	if key := orderKeyFor(w.rv.agent, w.rv.agentAt); key != "" {
		if id, ok := p.m.ID(key); ok {
			p.list.ScrollToItem(id)
		}
	}
	h.Invalidate()
	return true
}

// syncOrderList refreshes the open Order results tab after the order or its
// walk changes (set, clear, reload). Does nothing if the tab is not open.
func (w *Workspace) syncOrderList() {
	p := w.orderPane()
	if p == nil {
		return
	}
	p.m.Set(orderEntries(w.rv.agent, w.rv.agentWalk, w.rv.agentAt))
	w.wakeUp()
}

// syncOrderMark updates the previously-current and newly-current rows in
// the open Order results tab via MB.SetHead.
func (w *Workspace) syncOrderMark(oldAt, newAt string) {
	p := w.orderPane()
	spec, wk := w.rv.agent, w.rv.agentWalk
	if p == nil || spec == nil || wk == nil || oldAt == newAt {
		return
	}
	var seen []string
	changed := false
	update := func(at string) {
		key := orderKeyFor(spec, at)
		if key == "" || slices.Contains(seen, key) {
			return
		}
		seen = append(seen, key)
		if key == orderLeftoverKey {
			if len(wk.places) > wk.nstops {
				changed = p.m.SetHead(key, orderLeftoverRow(wk, newAt)) || changed
			}
			return
		}
		k, err := strconv.Atoi(at[1:])
		if err != nil || k < 0 || k >= len(spec.stops) {
			return
		}
		id := "s" + strconv.Itoa(k)
		_, bound := wk.at[id]
		changed = p.m.SetHead(key, orderStopRow(k, spec.stops[k], bound, bound && newAt == id)) || changed
	}
	update(oldAt)
	update(newAt)
	if changed {
		if key := orderKeyFor(spec, newAt); key != "" {
			if id, ok := p.m.ID(key); ok && !slices.Contains(p.list.Visible(), id) {
				p.list.ScrollToItem(id)
			}
		}
		w.wakeUp()
	}
}

// orderAction handles a click on a stop or leftover cell in the Order list.
func (w *Workspace) orderAction(h port.Host, p *mbPane, action string) bool {
	if s, ok := strings.CutPrefix(action, actOrderStop); ok {
		idx, err := strconv.Atoi(s)
		if err != nil {
			return false
		}
		wk := w.rv.agentWalk
		if wk == nil || w.rv.agent == nil {
			w.say("No review order")
			return true
		}
		k, ok := wk.at["s"+strconv.Itoa(idx)]
		if !ok {
			w.say("Stop dropped")
			return true
		}
		w.jumpOrderPlace(h, wk, k)
		return true
	}
	if action == actOrderLeftover {
		wk := w.rv.agentWalk
		if wk == nil || wk.nstops >= len(wk.places) {
			w.say("No leftover changes")
			return true
		}
		w.jumpOrderPlace(h, wk, wk.nstops)
		return true
	}
	return false
}

func orderSnapItem(p *mbPane, id view.ItemID) (view.Item, bool) {
	snap := p.list.Painted()
	if snap == nil {
		snap = p.m.Snapshot()
	}
	if snap == nil {
		return view.Item{}, false
	}
	if ix, ok := snap.(view.Indexed); ok {
		if i, ok := ix.Index(id); ok {
			return snap.Item(i), true
		}
		return view.Item{}, false
	}
	for i := range snap.Len() {
		if it := snap.Item(i); it.ID == id {
			return it, true
		}
	}
	return view.Item{}, false
}

// orderRowAction returns the order jump action of header item id in p ("" for
// non-clickable rows such as the group heading or a dropped stop).
func orderRowAction(p *mbPane, id view.ItemID) string {
	it, ok := orderSnapItem(p, id)
	if !ok || it.Kind != view.Header || it.Head == nil {
		return ""
	}
	for _, c := range it.Head.Cells {
		if strings.HasPrefix(c.Action, actOrderStop) || c.Action == actOrderLeftover {
			return c.Action
		}
	}
	return ""
}

// orderHeadPress handles a click on the blank area of a row in the Order list.
func (w *Workspace) orderHeadPress(h port.Host, p *mbPane, id view.ItemID) bool {
	if act := orderRowAction(p, id); act != "" {
		return w.orderAction(h, p, act)
	}
	if it, ok := orderSnapItem(p, id); ok && it.Kind == view.Header && it.Head != nil && it.Head.Kind == view.HeadItem {
		w.say("Stop dropped")
		return true
	}
	return false
}

// jumpOrderPlace lands on place k of wk exactly as agentStep does (same caret,
// scroll, highlight and folded-file unfold), and additionally unhides any
// hidden section that hides the explicitly clicked stop.
func (w *Workspace) jumpOrderPlace(h port.Host, wk *orderWalk, k int) bool {
	if wk == nil || k < 0 || k >= len(wk.places) {
		return false
	}
	p := &wk.places[k]
	msg := placeMsg(wk, k)
	w.jumped = true
	if !p.context && w.rv.shown != nil && w.rv.hide != 0 {
		unsaved := w.unsavedHidden()
		var secs []reviewdoc.Section
		for _, c := range p.items {
			if it, ok := w.rv.shown.Item(c); ok && w.hidden(it, unsaved) {
				if sec := it.Section(); !slices.Contains(secs, sec) {
					secs = append(secs, sec)
				}
			}
		}
		if len(secs) > 0 {
			if !w.focusIs(kindReview) || !w.reviewShown() {
				w.toReview(h)
			}
			for _, sec := range secs {
				w.hideSection(sec, false)
			}
			for _, c := range p.items {
				w.openFileOf(c)
			}
			w.clearHere()
			w.landLater(func(h port.Host) { w.landPlaceDeferred(h, p, msg) })
			old := w.rv.agentAt
			w.rv.agentAt = p.id
			w.syncOrderMark(old, p.id)
			w.say("%s · loading…", msg)
			return true
		}
	}
	out, outMsg := w.landPlace(h, p, msg)
	if out == landNone || out == landHidden {
		return false
	}
	old := w.rv.agentAt
	w.rv.agentAt = p.id
	w.syncOrderMark(old, p.id)
	w.say("%s", outMsg)
	return true
}

// orderTabTitle is the right-hand summary counter for the Order results tab.
func (w *Workspace) orderTabTitle() string {
	spec, wk := w.rv.agent, w.rv.agentWalk
	if spec == nil || wk == nil {
		return "no order"
	}
	s := plural(len(spec.stops), "stop")
	if left := len(wk.places) - wk.nstops; left > 0 {
		s += " · " + strconv.Itoa(left) + " leftover"
	}
	if wk.dropped > 0 {
		s += " · " + strconv.Itoa(wk.dropped) + " dropped"
	}
	return s
}
