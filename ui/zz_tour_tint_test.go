package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/decor"
	"github.com/somefunprojects/kaagaz/wire"
)

// A tour's stops carry their file's change marks (the file tab's own
// diff, t.chg), cut to the lines each stop shows; results of searches and
// references do not.

func ttLines(f string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("%s line %d\n", f, i+1)
	}
	return out
}

// ttRig: base c.go (20 lines), d.go (9), e.go (5); in the working tree
// c.go has lines 3-4 and 6-7 changed and line 16 removed, d.go line 4
// changed. a.go is the tab open; c, d, e are never opened in a tab.
func ttRig(t *testing.T) (*Loop, *surface) {
	t.Helper()
	c, d, e := ttLines("c", 20), ttLines("d", 9), ttLines("e", 5)
	base := map[string]string{"a.go": "package a\n", "pkg/c.go": strings.Join(c, ""), "pkg/d.go": strings.Join(d, ""), "pkg/e.go": strings.Join(e, "")}
	c[2], c[3], c[5], c[6] = "c three changed\n", "c four changed\n", "c six changed\n", "c seven changed\n"
	c = append(c[:15], c[16:]...)
	d[3] = "d four changed\n"
	disk := map[string]string{"pkg/c.go": strings.Join(c, ""), "pkg/d.go": strings.Join(d, "")}
	l, s := chgLoop(t, base, disk, "a.go")
	return l, s
}

const ttTour = `# Tint

One.
pkg/c.go:2-3

Two.
pkg/c.go:7-9

Three.
pkg/d.go:4-4

Four.
pkg/c.go:11-13

Five.
pkg/c.go:15-17

Six.
pkg/e.go:1-2
`

func ttReq(t *testing.T, w *Workspace, text string) wire.ShowRequest {
	t.Helper()
	root, _ := filepath.EvalSymlinks(w.cfg.Root)
	title, parts, ps := wire.ParseTour(text)
	if len(ps) > 0 {
		t.Fatalf("tour refused: %v", ps)
	}
	for i := range parts {
		if st := parts[i].Stop; st != nil {
			r := *st
			r.Path = filepath.Join(root, r.Path)
			parts[i].Stop = &r
		}
	}
	return wire.ShowRequest{Kind: wire.ShowTour, Title: title, Tour: parts, From: wire.Origin{Program: "kgz tour"}}
}

// ttOpen shows the tour (asked: it takes a side) and waits for its marks.
func ttOpen(t *testing.T, l *Loop, s *surface) (*mbPane, []mbExcerpt) {
	t.Helper()
	w := l.W
	req := ttReq(t, w, ttTour)
	_, xs, err := NewControl(w, wire.NewHub(nil)).checks().showTour(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.openTour(s.h, req.Title, req.Tour, xs, true); err != nil {
		t.Fatal(err)
	}
	s.settle()
	p := w.listResults()
	if p == nil || p.by != byTour || len(p.stops) != 6 {
		t.Fatal("premise: no tour of 6 stops shown")
	}
	s.until("the tour's marks", func() bool { return ttStop(t, p, 0) != "" && !w.Busy() })
	return p, xs
}

// ttItem is the text item of results p whose key is key.
func ttItem(t *testing.T, p *mbPane, key string) *view.TextItem {
	t.Helper()
	id, ok := p.m.ID(key)
	if !ok {
		t.Fatalf("no item %q", key)
	}
	snap := p.m.Snapshot()
	for i := range snap.Len() {
		if it := snap.Item(i); it.ID == id && it.Text != nil {
			return it.Text
		}
	}
	t.Fatalf("item %q has no text", key)
	return nil
}

// ttMarks is the change marks the pane puts on it ("Lfirst-Llast", 1-based),
// whole document asked; a removed-lines triangle or a clickable bar fails.
func ttMarks(t *testing.T, p *mbPane, it *view.TextItem) string {
	t.Helper()
	ds := it.Doc.Buf.Snapshot()
	text := ds.Text()
	var out []string
	for _, sp := range p.list.Decor(it)(ds, 0, text.Len()) {
		if sp.Tick != decor.TickChange {
			continue
		}
		if sp.Dot != 0 || sp.BarKey != 0 {
			t.Fatalf("a removed-lines triangle or clickable bar in a results list: %+v", sp)
		}
		if sp.LineBg == 0 || sp.Bar == 0 {
			t.Fatalf("a change mark with no wash or bar: %+v", sp)
		}
		out = append(out, fmt.Sprintf("L%d-L%d", text.OffsetToPoint(sp.From).Line+1, text.OffsetToPoint(max(sp.From, sp.To-1)).Line+1))
	}
	return strings.Join(out, " ")
}

func ttStop(t *testing.T, p *mbPane, i int) string {
	t.Helper()
	return ttMarks(t, p, ttItem(t, p, p.stops[i].code))
}

// tabMarks is the file tab's own marks of path, as chgMarked says them.
func tabMarks(w *Workspace, path string) string {
	tb := w.tabs[path]
	if tb == nil {
		return "<no record>"
	}
	cur := w.cur
	w.cur = tb
	defer func() { w.cur = cur }()
	return chgMarked(w)
}

func TestZZTourTintStopsCarryTheirHunks(t *testing.T) {
	l, s := ttRig(t)
	w := l.W
	p, _ := ttOpen(t, l, s)
	for _, path := range []string{"pkg/c.go", "pkg/d.go", "pkg/e.go"} {
		if tb := w.tabs[path]; tb == nil || w.fileTab(tb) != nil {
			t.Fatalf("premise: %s is read for the tour and not a tab", path)
		}
	}
	if got := tabMarks(w, "pkg/c.go"); got != "L3-L4 L6-L7 ^L16" {
		t.Fatalf("premise: c.go's own diff %q", got)
	}
	for i, want := range []string{
		"L3-L3", // 2-3: the hunk L3-L4 straddles its last line, cut there
		"L7-L7", // 7-9: the hunk L6-L7 straddles its first line, cut there
		"L4-L4", // a stop of one line, changed
		"",      // 11-13: no change in its lines
		"",      // 15-17: lines removed at L16: no triangle in a tour
		"",      // e.go: no change in the file
	} {
		if got := ttStop(t, p, i); got != want {
			t.Errorf("stop %d (%s): marks %q, want %q", i+1, p.stops[i].code, got, want)
		}
	}
}

func TestZZTourTintStopsAfterCloseCostNothing(t *testing.T) {
	l, s := ttRig(t)
	w := l.W
	ttOpen(t, l, s)
	tb := w.tabs["pkg/c.go"]
	if !w.chgShown(tb) {
		t.Fatal("premise: the shown tour holds c.go")
	}
	w.Run(s.h, CmdTabClose)
	s.settle()
	if w.listResults() != nil && w.listResults().by == byTour {
		t.Fatal("premise: the tour is still shown")
	}
	if w.chgShown(tb) {
		t.Fatal("c.go counts as shown with the tour closed")
	}
	if tb.chg.base != nil {
		t.Error("c.go's base text is kept with no view of it")
	}
	landed := tb.chg.landed
	ttType(t, tb, 11, "typed here\n")
	s.settle()
	if _, due := w.chgDue(tb, tb.doc.Buf.Snapshot()); due || tb.chg.running || tb.chg.landed != landed {
		t.Fatalf("c.go diffed with no view of it: due %v running %v landed %d -> %d", due, tb.chg.running, landed, tb.chg.landed)
	}
}

// ttType replaces line (1-based) of tb's text with s, as typing would.
func ttType(t *testing.T, tb *tab, line int, s string) {
	t.Helper()
	snap := tb.doc.Buf.Snapshot()
	text := snap.Text()
	a, b := text.LineStart(line-1), text.LineStart(line)
	cs, err := change.New(text.Len(), change.Replace{Start: a, End: b, Text: s})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tb.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: snap.Rev(), Changes: cs, Group: buffer.GroupNew}); err != nil {
		t.Fatal(err)
	}
}

func TestZZTourTintFollowsTypingAndAgentWrites(t *testing.T) {
	l, s := ttRig(t)
	w := l.W
	p, _ := ttOpen(t, l, s)
	tb := w.tabs["pkg/c.go"]
	key0 := p.list.LaneKey()
	ttType(t, tb, 12, "c twelve typed\n")
	s.until("the typed line marked in stop 4", func() bool { return ttStop(t, p, 3) == "L12-L12" })
	if key := p.list.LaneKey(); key == key0 {
		t.Error("the tour's lane key did not change when a diff landed: its ticks stay stale")
	}
	// typed back as it was: the mark goes (content, not time)
	ttType(t, tb, 12, "c line 12\n")
	s.until("the mark gone with the text as the base's", func() bool { return ttStop(t, p, 3) == "" && !w.Busy() })

	// an agent rewrites d.go: line 4 as the base's again, line 5 changed
	d := ttLines("d", 9)
	d[4] = "d five by agent\n"
	if err := os.WriteFile(filepath.Join(w.cfg.Root, "pkg/d.go"), []byte(strings.Join(d, "")), 0o644); err != nil {
		t.Fatal(err)
	}
	w.CheckDisk("pkg/d.go")
	s.until("d.go's stop unmarked after the agent's write", func() bool {
		return tabMarks(w, "pkg/d.go") == "L5-L5" && ttStop(t, p, 2) == "" && !w.Busy()
	})
}

func TestZZTourTintSameSpansAsTheFileTab(t *testing.T) {
	l, s := ttRig(t)
	w := l.W
	p, _ := ttOpen(t, l, s)
	if err := w.Open(s.h, "pkg/c.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	tb := w.tabs["pkg/c.go"]
	v := w.fileTab(tb)
	if v == nil || w.whereIs(v) == w.whereIs(w.resultsTab(p)) || w.listResults() != p {
		t.Fatal("premise: c.go a tab on one side, the tour shown on the other")
	}
	landed := tb.chg.landed
	ttType(t, tb, 7, "c seven typed again\n")
	s.until("marks after typing", func() bool { return tb.chg.landed > landed && !w.Busy() })
	if n := tb.chg.landed - landed; n != 1 {
		t.Errorf("one edit, %d diffs landed: the tour and the tab diff it once", n)
	}
	// the tab's spans, cut to stop 2's lines, are the tour's
	snap := tb.doc.Buf.Snapshot()
	text := snap.Text()
	var tab []string
	for _, sp := range w.changeMarksFor(tb, v.ed, snap, text.LineStart(6), text.LineEnd(8)) {
		if sp.LineBg != 0 {
			tab = append(tab, fmt.Sprintf("L%d-L%d", max(7, text.OffsetToPoint(sp.From).Line+1), min(9, text.OffsetToPoint(sp.To-1).Line+1)))
		}
	}
	if got, want := ttStop(t, p, 1), strings.Join(tab, " "); got != want || got != "L7-L7" {
		t.Fatalf("stop 2 %q, the tab's %q (want L7-L7)", got, want)
	}
}

func TestZZTourTintNoneInSearchOrRefs(t *testing.T) {
	l, s := ttRig(t)
	w := l.W
	_, xs := ttOpen(t, l, s)
	for _, by := range []string{byShow + "search", byShow + "dt show", byOpen} {
		if err := w.openResults(s.h, by, "q "+by, xs, true); err != nil {
			t.Fatal(err)
		}
		s.settle()
		p := w.listResults()
		if p == nil || p.by != by {
			t.Fatalf("premise: results %q not shown", by)
		}
		for _, x := range xs {
			key := "code|" + x.spec + "#0"
			if _, ok := p.m.ID(key); !ok {
				continue
			}
			if got := ttMarks(t, p, ttItem(t, p, key)); got != "" {
				t.Errorf("%s results, %s: change marks %q", by, x.spec, got)
			}
		}
	}
}

// A read-only copy past the review's cap (no Doc of the file) gets no
// marks and does not panic; an item with no window (the file entered
// whole) gets all of them but the triangle.
func TestZZTourTintCopyGetsNone(t *testing.T) {
	l, s := ttRig(t)
	w := l.W
	p, _ := ttOpen(t, l, s)
	tb := w.tabs["pkg/c.go"]
	cp := &view.TextItem{Doc: view.NewDocument(tb.doc.Buf.Snapshot().Text().String(), buffer.Options{}), Path: "pkg/c.go", Locked: "read-only copy"}
	if got := ttMarks(t, p, cp); got != "" {
		t.Fatalf("a copy got marks %q", got)
	}
	whole := &view.TextItem{Doc: tb.doc, Path: "pkg/c.go"}
	if got := ttMarks(t, p, whole); got != "L3-L4 L6-L7" {
		t.Fatalf("the file entered whole: marks %q, want L3-L4 L6-L7", got)
	}
}
