package ui

import (
	"slices"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// callOrder is the review's call order (reviewdoc.CallOrder), by item key
// (reviewdoc.OrderKeys). It is fixed once per review base: a load of the
// same base keeps the places of the items it still has and puts the items
// that are new to it at the end, in their own call order, so the order
// does not jump while an agent edits. Only a load let into the pane whole
// (not torn, not one read again for being coarse) replaces it. Held with
// the open review, in memory only; immutable once made (the loader makes
// the next one, off the UI goroutine), so a step is lookups, not a pass
// over the review (R102).
type callOrder struct {
	doc *reviewdoc.Doc // the document it was made with
	// ranked: doc's items in rank order (Doc.Ranked), what the agent
	// order indexes (agentorder.go): the same in every layout
	ranked []*reviewdoc.Item
	scope  string
	keys   []string       // every key, in order
	rank   map[string]int // keys' places
	// the items of the document it was made with, in call order: their
	// content ids and keys, and the place of each in seq
	seq   []reviewdoc.ContentID
	key   []string
	at    map[reviewdoc.ContentID]int
	atKey map[string]int
	// what a hidden section hides of it, so that a step past thousands of
	// hidden items is lookups too (hidesections.go): per hide class
	// (hideClass), the next and previous places in seq of an item of
	// that class; and in the document's row order, each item's place
	// (rowAt) and per class the items before each place (rowPre)
	next, prev [][]int32
	rowAt      map[reviewdoc.ContentID]int32
	rowPre     [][]int32
}

// items is co's document's items in rank order: ranked, or Doc.Ranked
// for an order made without it.
func (co *callOrder) items() []*reviewdoc.Item {
	if co.ranked != nil {
		return co.ranked
	}
	return co.doc.Ranked()
}

// hideClasses is the number of hide classes: 0 for an item no section
// hides (reviewcomp.Kept), else its section's number.
var hideClasses = len(reviewdoc.Sections) + 1

// hideClass is item it's hide class.
func hideClass(it *reviewdoc.Item) int {
	if reviewcomp.Kept(it) {
		return 0
	}
	return int(it.Section())
}

// hideIndex makes co's next, prev, rowAt and rowPre for doc.
func (co *callOrder) hideIndex(doc *reviewdoc.Doc, items []*reviewdoc.Item) {
	n := len(items)
	co.next, co.prev, co.rowPre = make([][]int32, hideClasses), make([][]int32, hideClasses), make([][]int32, hideClasses)
	cls := make([]int, n)
	for i, it := range items {
		cls[i] = hideClass(it)
	}
	for c := range hideClasses {
		nx, pv := make([]int32, n+1), make([]int32, n+1)
		nx[n] = int32(n)
		for i := n - 1; i >= 0; i-- {
			nx[i] = nx[i+1]
			if cls[i] == c {
				nx[i] = int32(i)
			}
		}
		last := int32(-1)
		for i := range n {
			if cls[i] == c {
				last = int32(i)
			}
			pv[i] = last
		}
		co.next[c], co.prev[c] = nx, pv
	}
	// the document's row order (placeholders' items in their place)
	var rows []*reviewdoc.Item
	for _, r := range doc.Rows {
		switch x := r.(type) {
		case *reviewdoc.ItemRow:
			rows = append(rows, x.Item)
		case *reviewdoc.Placeholder:
			rows = append(rows, x.Items...)
		}
	}
	co.rowAt = make(map[reviewdoc.ContentID]int32, len(rows))
	for c := range hideClasses {
		co.rowPre[c] = make([]int32, len(rows)+1)
	}
	for i, it := range rows {
		co.rowAt[it.Content] = int32(i)
		k := hideClass(it)
		for c := range hideClasses {
			co.rowPre[c][i+1] = co.rowPre[c][i]
		}
		co.rowPre[k][i+1]++
	}
}

// nextCallOrder is the call order after a load that built doc, from prev,
// the one before it (nil for none). Run with the load, off the UI
// goroutine.
func nextCallOrder(prev *callOrder, doc *reviewdoc.Doc) *callOrder {
	if doc == nil {
		return prev
	}
	ranked := doc.Ranked() // the walk is the same in every layout (layout.go)
	keys := reviewdoc.OrderKeys(ranked)
	keyOf := make(map[*reviewdoc.Item]string, len(keys))
	for i, it := range ranked {
		keyOf[it] = keys[i]
	}
	co := &callOrder{doc: doc, scope: doc.Scope, rank: make(map[string]int, len(keys)), ranked: ranked}
	add := func(k string) {
		if _, ok := co.rank[k]; !ok {
			co.rank[k] = len(co.keys)
			co.keys = append(co.keys, k)
		}
	}
	placed := reviewdoc.CallOrder(ranked) // the binary section's items are not in it
	if prev != nil && prev.scope == doc.Scope {
		present := make(map[string]bool, len(placed))
		for _, it := range placed {
			present[keyOf[it]] = true
		}
		for _, k := range prev.keys {
			if present[k] {
				add(k)
			}
		}
	}
	for _, it := range placed {
		add(keyOf[it])
	}
	items := slices.Clone(placed)
	slices.SortFunc(items, func(a, b *reviewdoc.Item) int { return co.rank[keyOf[a]] - co.rank[keyOf[b]] })
	co.at = make(map[reviewdoc.ContentID]int, len(items))
	co.atKey = make(map[string]int, len(items))
	for i, it := range items {
		co.seq = append(co.seq, it.Content)
		co.key = append(co.key, keyOf[it])
		co.at[it.Content] = i
		co.atKey[keyOf[it]] = i
	}
	co.hideIndex(doc, items)
	return co
}

// callStep puts the caret on the next (or previous) item of the review in
// call order, as itemStep does in the review's order, and says its place.
// It goes on from the item the caret is in (or whose head it is on), else
// from the item the last call step landed on, found by its key: an item an
// agent edited is still that item. An item with no text to hold the caret
// (folded, or an empty file) is landed on at its head. At the end it stops.
func (w *Workspace) callStep(h port.Host, fwd bool) {
	if wk := w.rv.agentWalk; w.rv.agent != nil && wk != nil {
		w.agentStep(h, wk, fwd) // an agent's order (agentorder.go)
		return
	}
	co, snap := w.rv.order, w.rv.code.src.Current()
	if co == nil || len(co.seq) == 0 {
		w.say("No more items in call order")
		return
	}
	cur := w.caretItem()
	if hd, ok := w.headWithCaret(); ok {
		cur = snap.ItemOf(hd)
		if it, in := w.rv.shown.Item(w.rv.code.lastFold); in && len(snap.FoldedItems(hd)) > 0 {
			cur = it // a folded file's head: the item the caret was in as it folded, not the run's first (setFileFold)
		}
	}
	k, ok := -1, false
	if cur != nil {
		k, ok = co.at[cur.Content]
	}
	if !ok && w.rv.callAt != "" {
		k, ok = co.atKey[w.rv.callAt]
	}
	if !fwd {
		if !ok {
			k = len(co.seq)
		}
	} else if !ok {
		k = -1
	}
	hidden := 0 // items of hidden sections passed by (hidesections.go)
	tail := func() string {
		if s := skippedWords(hidden); s != "" {
			return " · " + s
		}
		return ""
	}
	unsaved := w.unsavedHidden()
	for {
		j := w.callNext(co, k, fwd, unsaved)
		if j < 0 || j >= len(co.seq) {
			hidden += abs(j-k) - 1
			break
		}
		hidden += abs(j-k) - 1
		k = j
		if w.landItem(h, co.seq[k]) {
			w.rv.callAt = co.key[k]
			w.say("call order %d/%d%s", k+1, len(co.seq), tail())
			return
		}
	}
	w.say("No more items in call order%s", tail())
}

// callNext is the place in co.seq after k (before it, !fwd) of the next
// item the code view may show: len(co.seq) (-1) for none. Every item
// between is hidden (hidesections.go). O(classes + unsaved), never a walk
// over the items hidden (R102).
func (w *Workspace) callNext(co *callOrder, k int, fwd bool, unsaved []reviewdoc.ContentID) int {
	best := len(co.seq)
	if !fwd {
		best = -1
	}
	if co.next == nil { // made without its index (a test's)
		if fwd {
			return k + 1
		}
		return k - 1
	}
	take := func(j int) {
		if fwd && j > k && j < best || !fwd && j < k && j > best {
			best = j
		}
	}
	for c := range hideClasses {
		if c != 0 && w.rv.hide.Has(reviewdoc.Section(c)) {
			continue
		}
		if fwd {
			if k+1 <= len(co.seq) {
				take(int(co.next[c][k+1]))
			}
		} else if k-1 >= 0 {
			take(int(co.prev[c][k-1]))
		}
	}
	for _, c := range unsaved { // shown though its section is hidden
		if j, ok := co.at[c]; ok {
			take(j)
		}
	}
	return best
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// landItem puts the caret at the start of item c's first live excerpt
// with its head at the top of the pane, or on its head when it has none;
// false when the code view does not show c. A folded file of c's opens
// first.
func (w *Workspace) landItem(h port.Host, c reviewdoc.ContentID) bool {
	w.rv.code.landAfter = nil // this landing is the latest
	if d := w.rv.shown; d == nil {
		return false
	} else if _, ok := d.Item(c); !ok {
		return false
	}
	if !w.openFileOf(c) { // its file folded: opened first (piece 10), landed on once shown
		w.landLater(func(h port.Host) { w.landItem(h, c) })
		return true
	}
	if reading, dirty := w.placeWaiting([]reviewdoc.ContentID{c}); reading || dirty {
		fn := func(h port.Host) { w.landItem(h, c) }
		if dirty {
			w.landLater(fn) // a landed read waits for the next frame's patchLanded
		} else {
			w.rv.code.landAfter = fn // read in flight: f.then wakes when it lands
		}
		return true
	}
	l, snap := w.reviewCode(), w.rv.code.src.Current()
	hd, ok := snap.Head(c)
	if !ok || l == nil {
		return false
	}
	for _, id := range snap.Texts(c) {
		i, ok := snap.Index(id)
		if !ok {
			continue
		}
		x := snap.Item(i)
		if x.Kind != view.TextWindow || x.Text == nil || x.Folded || l.EditorOf(x.ID) == nil {
			continue
		}
		at := 0 // a read-only copy of the review's text has no window: its start
		if x.Text.Window != nil {
			bs := x.Text.Doc.Buf.Snapshot()
			win, ok := x.Text.Window(bs)
			if !ok {
				continue
			}
			at = bs.Text().LineStart(win.First)
		}
		l.FocusItem(paneHost{h}, x.ID)
		l.EditorOf(x.ID).SelectRange(paneHost{h}, at, at)
		l.ScrollToItem(hd)
		return true
	}
	w.landHead(h, c)
	l.ScrollToItem(hd)
	w.wakeUp()
	return true
}
