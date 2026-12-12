package ui

import (
	"fmt"
	"slices"

	"github.com/somefunprojects/kaagaz/internal/display"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/ui/mbuf"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

// ---------------------------------------------------------------- tours
//
// A tour (kgz tour, notes/design/22-tours.md, landing 1) is a results tab
// whose entries carry the agent's words: the title, then each paragraph as
// written and each stop as its sentence ("N of M", wrapped), the file's
// usual head and a live excerpt of exactly the lines named. Everything
// else is the results tab's: excerpts are windows on the files' own
// documents, bound by markers (they move with edits, and text that is gone
// is a Gone item under its sentence), folds, comments, undo, enter, back.
// The item keys do in a tour what they do in any results tab: nothing
// (stepping between stops was taken out of landing 1, manager ruling
// 2026-11-28; landing 2 may bring it back). A tour asked late (the
// person used the screen since, or something newer is on it) is made or
// filled in its tab behind, and takes neither a side nor the keys
// (openTourBehind; "a late Show does not take the pane"). The tour lives
// until its tab closes or a tour of the same title replaces it; nothing is
// kept on disk.
//
// Landing 2 (R40(b), design 22 §3): a stop whose own lines are not the
// text they were at hand-over says so on its sentence row ("code changed
// since this was written"), until the text is that again (tourMarks). No
// before/after.

// byTour is who asks for a tour's results: with the title, a tour's
// identity, whatever program sent it (a tour of the same title replaces
// it; results of other askers never do).
const byTour = "tour"

// tourStop is one stop of a tour tab: the keys of its sentence's row, its
// file's head and its excerpt; the row's words; and the one hash of the
// stop's own lines as they were at hand-over (mbuf.MB.Sum), taken when
// the excerpt first shows text (at the Show for a file read already, when
// the read lands otherwise; has false until then).
type tourStop struct {
	sentence, head, code string
	cells                []view.HeadCell // "N of M" and the sentence
	sum                  [32]byte
	has                  bool
}

// tourCodeChanged is the mark of a stop's sentence row (dim, after the
// sentence).
const tourCodeChanged = "· code changed since this was written"

// row is the stop's sentence row, with the "code changed" mark if changed.
func (st *tourStop) row(changed bool) *view.HeadRow {
	cells := st.cells
	if changed {
		cells = append(slices.Clip(cells), view.HeadCell{Role: view.CellDim, Text: tourCodeChanged})
	}
	return &view.HeadRow{Kind: view.HeadItem, Wrap: true, Cells: cells}
}

// tourMarks brings p's stops' rows up to date with their text: a stop
// with no hash yet takes it of the text its excerpt shows now (hand-over:
// the Show, or the read landing); one with a hash is marked while the
// text its excerpt shows is another (typing, an agent's write, undo, a
// merge, a reload; anywhere its lines are). A stop with no text (loading,
// Gone, its lines deleted) has no mark: its item says what it is. Asked
// at the Show, as each file read lands and before each frame that paints
// the tab, so the mark is never a frame late on screen; nothing listens
// to edits. A row changes only when its mark does (mbuf.MB.SetHead).
func (p *mbPane) tourMarks() {
	for i := range p.stops {
		st := &p.stops[i]
		sum, ok := p.m.Sum(st.code)
		if ok && !st.has {
			st.sum, st.has = sum, true
		}
		p.m.SetHead(st.sentence, st.row(ok && sum != st.sum))
	}
}

// openTour shows the tour title (parts, whose stops are xs, checked) as
// its results tab and gives it the keys, as a Show of several references
// does (openResultsFrom); behind (a late Show), only makes or fills its
// tab (openTourBehind).
func (w *Workspace) openTour(h port.Host, title string, parts []wire.TourPart, xs []mbExcerpt, asked bool) error {
	return w.openTourAs(h, title, parts, xs, asked, false)
}

// openTourAs is openTour, behind if late (Control.Show's late Show).
func (w *Workspace) openTourAs(h port.Host, title string, parts []wire.TourPart, xs []mbExcerpt, asked, behind bool) error {
	es, stops, err := tourEntries(title, parts, xs, w.rel)
	if err != nil {
		return err
	}
	// asked again: every stop is bound anew to the lines named, as they
	// are now (the Show's check read them), and hashed again; an excerpt
	// of the tour before that moved, or whose text was deleted, is not
	// kept in its place. One shared and unmoved is bound to the same lines.
	for _, old := range w.results() {
		if old.title == title && old.by == byTour {
			for _, st := range stops {
				old.m.Forget(st.code)
			}
		}
	}
	var p *mbPane
	if behind {
		p = w.openTourBehind(h, title, xs, es)
	} else {
		p = w.openEntries(h, byTour, title, xs, es, len(xs), false, asked)
	}
	p.stops = stops
	p.tourMarks() // the hashes of the stops already read: hand-over
	return nil
}

// openTourBehind is a late tour: its tab, the one of that title or a new
// one at the end of the side with the keys, gets the entries; no side's
// shown tab changes, the keys stay where they are, and the strip says it
// is ready.
func (w *Workspace) openTourBehind(h port.Host, title string, xs []mbExcerpt, es []mbuf.Entry) *mbPane {
	var v *vtab
	for _, p := range w.results() {
		if p.title == title && p.by == byTour {
			v = w.resultsTab(p)
		}
	}
	if v == nil {
		v = &vtab{kind: kindResults, res: w.newResults(byTour, title), order: w.nextOrder()}
		w.addTab(w.kside, v)
	}
	w.fill(v.res, xs, es, len(xs))
	w.navSweep()
	w.say("Tour ready in tab: %s (screen in use)", display.SafeLine(v.res.name()))
	h.Invalidate()
	return v.res
}

// tourEntries makes a tour's entries: the title; per paragraph a row per
// line; per stop its sentence, then its file's head and excerpt as
// mbEntries makes them (named the same: a tour asked again keeps the
// excerpts it shares with the one it replaces, with their carets). Every
// row of words wraps: nothing the agent wrote is cut at the pane's side,
// and all of it is escaped (untrusted text).
func tourEntries(title string, parts []wire.TourPart, xs []mbExcerpt, name func(string) (string, error)) ([]mbuf.Entry, []tourStop, error) {
	n := 0
	for _, pt := range parts {
		if pt.Stop != nil {
			n++
		}
	}
	if n != len(xs) || n == 0 {
		return nil, nil, fmt.Errorf("a tour of %d stop(s) has %d excerpt(s)", n, len(xs))
	}
	es := []mbuf.Entry{{Key: "tour|title", Head: &view.HeadRow{Kind: view.HeadLane, Wrap: true,
		Cells: []view.HeadCell{{Role: view.CellTitle, Text: display.SafeLine(title)}}}}}
	var stops []tourStop
	k, para := 0, 0
	for _, pt := range parts {
		if pt.Stop == nil {
			para++
			for i, line := range pt.Lines {
				es = append(es, mbuf.Entry{Key: fmt.Sprintf("tour|p%d|%d", para, i), Head: &view.HeadRow{Kind: view.HeadNotice, Wrap: true,
					Cells: []view.HeadCell{{Role: view.CellWords, Text: display.SafeLine(line)}}}})
			}
			continue
		}
		x, _, err := mbEntries(xs[k:k+1], name)
		if err != nil {
			return nil, nil, err
		}
		st := tourStop{sentence: "stop|" + x[1].Key, head: x[0].Key, code: x[1].Key, cells: []view.HeadCell{
			{Role: view.CellDim, Text: fmt.Sprintf("%d of %d", k+1, n)},
			{Role: view.CellWords, Text: display.SafeLine(pt.Text)},
		}}
		stops = append(stops, st)
		es = append(es, mbuf.Entry{Key: st.sentence, Head: st.row(false)})
		es = append(es, x...)
		k++
	}
	return es, stops, nil
}
