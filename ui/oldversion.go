package ui

import (
	"bytes"
	"slices"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/changeset"
	"github.com/somefunprojects/kaagaz/review/ledger"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/ui/mbuf"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/decor"
)

// ---------------------------------------------------------------- the old version of a review item's file
//
// Open Old Version (CmdOpenOld) shows the file of the review item the keys
// are on as it was at the review's base: a results tab (byOld, titled
// "old: PATH") holding one item, the whole base text, read-only, the bytes
// the change removed washed red. It is the old version of (base path, base
// bytes) and nothing else. Its document is made of the bytes the review
// holds and is no file by construction: it is in no w.tabs (so nothing
// saves, polls, restores, comments on or sends it), and its item is an
// mbuf.Entry.Own, which never has a path (no lookup, Open or marks).

// byOld asks for an old version (oldversion.go).
const byOld = "old"

// oldReadOnly is why an old version cannot be edited: the status word.
const oldReadOnly = "old version"

// oldText is an old-version tab's: what it was made of and shows.
type oldText struct {
	path    string         // the base path
	base    []byte         // the base bytes the document was made of (the review's)
	doc     *view.Document // made of base; no file
	removed [][2]int       // document offsets [from, to) of the bytes the change removed
	of      *ledger.Ledger // the load removed was worked out from: a mark keeps it
	at      int            // document offset the caret goes to once laid out (mbPainted)
}

// openOld is CmdOpenOld: the old version of the targeted item's file in the
// side the review is not in (made if none), at the item's first base byte,
// with the keys. The same base again is the same tab, placed anew.
func (w *Workspace) openOld(h port.Host) bool {
	if it, t := w.targetItem(), w.rv.oldTab; t != nil && oldWhy(it) == "" {
		if path, _, _ := it.BaseFile(); t.title == "old: "+path {
			w.rv.oldTab = nil // what the person opens is theirs: following never drops it
		}
	}
	return w.openOldOf(h, w.targetItem())
}

// openOldOf is openOld of item it.
func (w *Workspace) openOldOf(h port.Host, it *reviewdoc.Item) bool {
	if why := oldWhy(it); why != "" {
		w.say("%s", why)
		return true
	}
	path, base, _ := it.BaseFile()
	title := "old: " + path
	var o *oldText
	for _, p := range w.results() {
		if p.by == byOld && p.title == title && bytes.Equal(p.old.base, base) {
			o = p.old
		}
	}
	fresh := o == nil
	if fresh {
		doc, err := view.NewDocumentBytes(base, buffer.Options{})
		if err != nil {
			w.say("Old version: %v", err)
			return true
		}
		doc.SetFixed(oldReadOnly)
		o = &oldText{path: path, base: base, doc: doc}
		o.wash(w.rv.shown)
	}
	first := -1
	for _, e := range it.Excerpts {
		for _, pt := range e.Parts {
			if first < 0 || pt.BaseOff < first {
				first = pt.BaseOff
			}
		}
	}
	o.at = o.docOff(max(0, first))
	item := &view.TextItem{Doc: o.doc, Locked: oldReadOnly, Decor: o.decor(w)}
	p := w.openEntries(h, byOld, title, nil, []mbuf.Entry{{Key: byOld, Own: item}}, 1, fresh, false)
	p.old = o
	p.target, _ = p.m.ID(byOld)
	p.touches = w.touches
	return true
}

// oldWhy is what openOldOf says where it refuses item it, "" where it opens
// its old version; the right-click menu's row asks it of the pressed item
// too (menuRows).
func oldWhy(it *reviewdoc.Item) string {
	if it == nil {
		return "Not in a review item"
	}
	_, base, ok := it.BaseFile()
	switch {
	case it.OldPath == "":
		return "No old version: added file"
	case !it.BaseRegular():
		return "No old version: not a regular file"
	case !ok:
		return "Old version too large to show"
	case changeset.IsBinary(base):
		return "Old version is binary"
	case bytes.HasPrefix(base, []byte{0xFF, 0xFE}) || bytes.HasPrefix(base, []byte{0xFE, 0xFF}):
		return "Old version is UTF-16" // decoded, its bytes are not the document's: no offset holds
	}
	return ""
}

// docOff is base offset b in o's document: the same byte but for a UTF-8
// byte order mark (not in the text) and each byte that is not UTF-8 (U+FFFD,
// three bytes: buffer.Open). CRLF and a lone CR are kept as they are.
func (o *oldText) docOff(b int) int {
	b = min(b, len(o.base))
	bom := 0
	if bytes.HasPrefix(o.base, []byte{0xEF, 0xBB, 0xBF}) {
		bom = 3
	}
	if b <= bom {
		return 0
	}
	if utf8.Valid(o.base[bom:b]) {
		return b - bom
	}
	off := 0
	for s := o.base[bom:b]; len(s) > 0; {
		r, n := utf8.DecodeRune(s)
		if r == utf8.RuneError && n == 1 {
			off += utf8.RuneLen(utf8.RuneError)
		} else {
			off += n
		}
		s = s[n:]
	}
	return off
}

// wash works out o.removed from doc's load: the bytes every item of doc
// with o's base (path and bytes, under any title) removed from it.
func (o *oldText) wash(doc *reviewdoc.Doc) {
	if doc == nil {
		return
	}
	o.removed, o.of = nil, doc.Ledger
	for _, it := range doc.Items {
		if path, base, ok := it.BaseFile(); !ok || path != o.path || !bytes.Equal(base, o.base) {
			continue
		}
		for _, e := range it.Excerpts {
			for _, pt := range e.Parts {
				if len(pt.Old) > 0 {
					o.removed = append(o.removed, [2]int{o.docOff(pt.BaseOff), o.docOff(pt.BaseOff + len(pt.Old))})
				}
			}
		}
	}
}

// still reports whether doc shows an item whose base is o's: its path and
// its bytes, under any title.
func (o *oldText) still(doc *reviewdoc.Doc) bool {
	if doc == nil {
		return false
	}
	for _, it := range doc.Items {
		if path, base, ok := it.BaseFile(); ok && path == o.path && bytes.Equal(base, o.base) {
			return true
		}
	}
	return false
}

// decor is the item's Decor: the removed bytes in the review's removed
// colours, ticked in the lane as changes. A span's lines are the
// document's own: every line it holds a byte of, a line end included.
func (o *oldText) decor(w *Workspace) func(*buffer.Snapshot, int, int) []decor.Span {
	return func(snap *buffer.Snapshot, from, to int) []decor.Span {
		var out []decor.Span
		for _, r := range o.removed {
			if r[1] > from && r[0] <= to {
				out = append(out, decor.Span{From: r[0], To: r[1], LineBg: w.th.Tints.RemovedTint, Bar: w.th.Removed, Tick: decor.TickChange})
			}
		}
		return out
	}
}

// oldShown decides every old-version tab where the review's shown document
// changes (refreshReview), before any frame paints it: a tab whose base the
// new document no longer holds closes, whatever a modal holds (it has no
// text to lose and asks nothing); one whose base it holds stays, its wash
// worked out again when the load changed (a mark keeps the load).
func (w *Workspace) oldShown() {
	doc := w.rv.shown
	for _, p := range w.results() {
		o := p.old
		switch {
		case o == nil:
		case !o.still(doc):
			v := w.resultsTab(p)
			w.dropTab(w.whereIs(v), v)
			p.close()
			w.navSweep()
			w.syncFocus(nopHost{})
			w.say("%s closed: base changed", p.name())
		case doc.Ledger != o.of:
			o.wash(doc)
			p.list.Rewindow()
		}
	}
}

// oldFollowStep is Old Version Follows Review (CmdOldFollow), each frame:
// while it is on and the keys are in the review, the old version beside the
// review is that of the item the keys are on, placed at it as Open Old
// Version places it, the keys left in the review. An item with no old
// version to show says why and leaves the other side as it is. A tab it
// made for another file goes when it places the next; a tab the person
// opened (before, or over one it made) stays.
func (w *Workspace) oldFollowStep(h port.Host) {
	rv := &w.rv
	if !rv.oldFollow || !w.focusIs(kindReview) || w.modal != nil || w.isHeldOff() || w.dropdown.open() || w.oldOnePane() {
		return // the review does not have the keys alone, or one pane shows: it catches up after
	}
	it := w.targetItem()
	if it == nil || it.Content == rv.oldAt {
		return
	}
	rv.oldAt = it.Content
	if why := oldWhy(it); why != "" {
		w.say("%s", why)
		return
	}
	had, was, keys := w.results(), rv.oldTab, w.kside
	rv.oldQuiet = true
	w.openOldOf(h, it)
	rv.oldQuiet = false
	if w.kside != keys { // its tab was carried out of the review's side, the keys with it
		w.kside = keys
		w.syncFocus(h)
	}
	if v := w.sideOf(other(w.whereIs(w.reviewTab()))); v != nil && v.cur != nil && v.cur.res != was {
		rv.oldTab = nil // a tab the person opened is never the step's to drop
		if p := v.cur.res; p != nil && p.by == byOld && !slices.Contains(had, p) {
			rv.oldTab = p
		}
	}
	if v := w.resultsTab(was); was != nil && was != rv.oldTab && v != nil {
		w.dropTab(w.whereIs(v), v)
		was.close()
		w.navSweep()
	}
}

// oldOnePane reports whether two sides could not both show: one pane at a
// time by layout, or two sides in a window too narrow for both. One side
// alone in a wide window is not that: the old version opens the second.
func (w *Workspace) oldOnePane() bool {
	return w.cfg.Layout == LayoutFile || w.twoSides() && w.lay.onePane
}

// oldFollowToggle is CmdOldFollow: on or off, said in the strip; on, the
// next frame places the item the keys are on.
func (w *Workspace) oldFollowToggle() {
	w.rv.oldFollow, w.rv.oldAt = !w.rv.oldFollow, reviewdoc.ContentID{}
	how := map[bool]string{true: "on", false: "off"}[w.rv.oldFollow]
	if w.rv.oldFollow && w.oldOnePane() {
		how = "on (needs two panes)" // oldFollowStep stands down while one pane shows
	}
	w.say("Old version follows review: %s", how)
}
