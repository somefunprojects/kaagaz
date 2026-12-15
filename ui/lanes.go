package ui

import (
	"fmt"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/claim"
	"github.com/somefunprojects/kaagaz/ui/reviewcomp"
	"github.com/somefunprojects/kaagaz/view"
)

// The lane strip (note 14 §7.2): above the code view's list, one equal
// segment per lane of the review (its sections since ruling R114: Code,
// Tests, Generated; an empty one has none), in the order of the page, each with its
// name, its count as text and a bar of its progress; the lane the reader is
// in is named strong, and a press on a segment goes to its lane. At
// any width a lane drops its count when name and count do not both fit its
// segment (the count is never cut mid-number); it is never a bare number. While the last load has failed, or the tree changed
// since loaded (R77), there are no lanes: an amber sentence
// for each has the strip's place, in view wherever the list is scrolled.
//
// It is navigation, not review: what it says the lanes' heads in the list
// say too. It takes its height from the pane, never
// from over the list, so no row is under it.

type laneSeg struct {
	id                  view.ItemID // the lane's head in the list
	name                string
	done, lapsed, total int
	cur                 bool
}

// laneSegs returns the lanes of the code view's list as the last frame
// painted it (the snapshot a press is aimed at), or as it is now before
// the first; none from the moment a sentence is to have their place.
func (w *Workspace) laneSegs() []laneSeg {
	l := w.reviewCode()
	if l == nil || len(w.stripSays()) > 0 {
		return nil
	}
	snap, _ := l.Painted().(*reviewcomp.Snapshot)
	if snap == nil {
		snap = w.rv.code.src.Current()
	}
	top := -1
	if vis := l.Visible(); len(vis) > 0 {
		if i, ok := snap.Index(vis[0]); ok {
			top = i
		}
	}
	// the lanes' heads only (kept with the snapshot): no scan of its rows
	// (R102)
	var out []laneSeg
	cur := -1
	for _, i := range snap.LaneHeads() {
		it := snap.Item(i)
		s := laneSeg{id: it.ID, done: it.Head.Done, lapsed: it.Head.Lapsed, total: it.Head.Total}
		if len(it.Head.Cells) > 0 {
			s.name = it.Head.Cells[0].Text
		}
		out = append(out, s)
		if top >= i {
			cur = len(out) - 1 // the lane of the first row in view (its head, or above it)
		}
	}
	if len(out) > 0 {
		out[max(cur, 0)].cur = true // above the first lane: the next one
	}
	return out
}

// stripSays is the sentences in the lanes' place, each with its short form.
func (w *Workspace) stripSays() (out [][2]string) {
	if w.reviewCode() == nil {
		return nil
	}
	if w.rv.err != "" {
		out = append(out, [2]string{claim.NotReloaded, claim.NotReloadedShort})
	}
	if w.rv.moved != "" {
		out = append(out, [2]string{claim.ChangedSinceLoaded, claim.ChangedShort})
	}
	return out
}

// laneRects lays out n equal segments in strip r: Space.Side in from its
// sides, Space.Gap between them.
func laneRects(r port.Rect, n int, sp view.Space) []port.Rect {
	if n == 0 {
		return nil
	}
	x0, x1 := r.Min.X+sp.Side, r.Max.X-sp.Side
	sw := max(0, (x1-x0-float32(n-1)*sp.Gap)/float32(n))
	out := make([]port.Rect, n)
	for i := range out {
		x := x0 + float32(i)*(sw+sp.Gap)
		out[i] = port.R(x, r.Min.Y, x+sw, r.Max.Y-sp.Divider)
	}
	return out
}

func (w *Workspace) paintLanes(c port.Canvas) {
	r := w.lay.lanes
	if r.Dx() <= 0 || r.Dy() <= 0 || w.shaper == nil {
		return
	}
	th := &w.th
	c.Fill(r, th.Panel)
	c.Fill(port.R(r.Min.X, r.Max.Y-th.Space.Divider, r.Max.X, r.Max.Y), th.Hairline)
	if n := len(w.lay.said); n > 0 {
		room, h := r.Dx()-2*th.Space.Side, (r.Dy()-th.Space.Divider)/float32(n)
		for i, s := range w.lay.said {
			said := s[0]
			if w.width(said) > room {
				said = s[1]
			}
			w.label(c, said, r.Min.X+th.Space.Side, r.Min.Y+float32(i)*h, h, room, th.NeedsYou)
		}
		return
	}
	segs := w.laneSegs()
	strong, plain := th.UI(view.StepSmall, 600), th.UI(view.StepSmall, 400)
	m := w.shaper.FontMetrics(plain)
	lh := m.Ascent + m.Descent // a label's line, then Unit, then the bar: the three centred in the segment
	for i, sr := range laneRects(r, len(segs), th.Space) {
		s := segs[i]
		top, h := sr.Min.Y+float32(int(max(0, (sr.Dy()-lh-th.Space.Unit-th.Space.Progress)/2))), lh+1 // a px for the baseline's snap (labelIn)
		bar := port.R(sr.Min.X, top+lh+th.Space.Unit, sr.Max.X, top+lh+th.Space.Unit+th.Space.Progress)
		name, f, col := s.name, plain, th.Secondary
		if s.cur {
			f, col = strong, th.Text
		}
		count := fmt.Sprintf("%d of %d", s.done, s.total)
		if w.cache.Get(w.shaper, name, f).Width+th.Space.Gap+w.cache.Get(w.shaper, count, plain).Width > sr.Dx() {
			count = "" // no room for both: the word stays, the bar still says how far
		}
		nw := w.labelIn(c, name, f, sr.Min.X, top, h, sr.Dx(), col)
		if count != "" {
			x := sr.Min.X + nw + th.Space.Gap
			w.labelIn(c, count, plain, x, top, h, sr.Max.X-x, th.Tertiary)
		}
		view.LaneBar(c, th, bar, s.done, s.lapsed, s.total)
	}
}

// pressLanes goes to the lane of the segment under p.
func (w *Workspace) pressLanes(h port.Host, p port.Point) {
	l, segs := w.reviewCode(), w.laneSegs()
	if len(w.lay.said) > 0 {
		return // a sentence was what the press was on
	}
	for i, sr := range laneRects(w.lay.lanes, len(segs), w.th.Space) {
		if l != nil && p.X >= sr.Min.X && p.X < sr.Max.X {
			l.ScrollToItem(segs[i].id)
			w.setFocus(h, paneRight)
			return
		}
	}
}
