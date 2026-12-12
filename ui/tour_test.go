package ui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// Tours, landing 1 (notes/design/22-tours.md §6): kgz tour's Show opens one
// results tab with the agent's words above live excerpts; the item keys
// do nothing there, as in any results tab; a bad tour shows nothing.

// tourOf parses text as kgz tour does, stops relative to x's root.
func tourOf(t *testing.T, x *controlled, text string) wire.ShowRequest {
	t.Helper()
	title, parts, ps := wire.ParseTour(text)
	if len(ps) > 0 {
		t.Fatalf("the test's tour is refused: %v", ps)
	}
	for i := range parts {
		if s := parts[i].Stop; s != nil {
			r := *s
			r.Path = filepath.Join(x.root, r.Path)
			parts[i].Stop = &r
		}
	}
	return wire.ShowRequest{Kind: wire.ShowTour, Title: title, Tour: parts, From: wire.Origin{Program: "kgz tour"}}
}

const tourText = `# How c reaches d

The answer: c hands over to d, once.

Here c starts.
pkg/c.go:2-3

And here, further down, c ends.
pkg/c.go:6-7

d takes it.
pkg/d.go:4-4
`

// stopAt is the stop (from 0) whose excerpt has the caret, or -1.
func stopAt(p *mbPane) int {
	f, _ := p.list.Focused()
	for i, s := range p.stops {
		if id, _ := p.m.ID(s.code); f != 0 && id == f && p.aim == 0 {
			return i
		}
	}
	return -1
}

// caretIn reports whether the caret is in the excerpt of stop spec
// ("pkg/d.go:4").
func caretIn(p *mbPane, spec string) bool {
	f, _ := p.list.Focused()
	id, ok := p.m.ID("code|" + spec + "#0")
	return ok && f != 0 && f == id
}

func TestTourShowsWordsAndStopsInOrder(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	v, err := x.show(t, tourOf(t, x, tourText))
	if err != nil {
		t.Fatal(err)
	}
	if v.Kind != wire.ShowTour || len(v.Refs) != 3 || !strings.Contains(v.Note, "3 stop(s)") {
		t.Fatalf("%+v", v)
	}
	p := x.l.W.listResults()
	if p == nil || p.title != "How c reaches d" || p.n != 3 || x.l.W.Focus() != "results" {
		t.Fatalf("no tour tab with the keys: %+v focus %s", p, x.l.W.Focus())
	}
	d := x.waitMB(t, "c line 2", "c line 7", "d line 4")
	order := []string{"lane: How c reaches d", "note: The answer: c hands over to d, once.",
		"item: 1 of 3 Here c starts.", "c line 2", "c line 3",
		"item: 2 of 3 And here, further down, c ends.", "c line 6", "c line 7",
		"item: 3 of 3 d takes it.", "d line 4"}
	at := -1
	for _, n := range order {
		i := strings.Index(d, n)
		if i < at || i < 0 {
			t.Fatalf("%q missing or out of order:\n%s", n, d)
		}
		at = i
	}
	// exactly the lines named
	for _, n := range []string{"c line 1", "c line 4", "c line 5", "c line 8", "d line 3", "d line 5"} {
		if strings.Contains(d, n) {
			t.Fatalf("%q is shown, not named:\n%s", n, d)
		}
	}
}

func TestTourWordsWrapAndAreEscaped(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	long := strings.Repeat("abcdefghijklmnopqrstuvwxyz0123456789 ", 39) + "end"
	title := strings.Repeat("T", 150) + " " + strings.Repeat("U", 140)
	text := "# " + title + "\n\nbidi ‮ here and \x1b[31m red and नमस्ते\n\n" + long + "\npkg/c.go:2-3\n"
	x.s.size = port.Point{X: 1100, Y: 6000} // every row in view, for the dump
	if _, err := x.show(t, tourOf(t, x, text)); err != nil {
		t.Fatal(err)
	}
	d := x.waitMB(t, "c line 2")
	x.s.size = port.Point{X: 520, Y: 6000}
	if strings.Contains(d, "‮") || strings.Contains(d, "\x1b") {
		t.Fatalf("unescaped text:\n%q", d)
	}
	if !strings.Contains(d, "नमस्ते") {
		t.Fatalf("non-ASCII text lost:\n%s", d)
	}
	x.s.c.keep = true
	x.s.frame()
	drawn := strings.Join(x.s.c.texts, "")
	for _, w := range []string{"end", strings.Repeat("T", 150), strings.Repeat("U", 140)} {
		if !strings.Contains(strings.ReplaceAll(drawn, " ", ""), w) {
			t.Fatalf("%.20q… is not drawn whole at a narrow width", w)
		}
	}
	pieces := 0 // a row cut at the side would draw the sentence as one clipped text
	for _, tx := range x.s.c.texts {
		if strings.Contains(tx, "abcdefghij") {
			pieces++
		}
	}
	if pieces < 5 {
		t.Fatalf("the sentence is drawn in %d piece(s) at a narrow width: not wrapped", pieces)
	}
	if n := strings.Count(drawn, "abcdefghijklmnopqrstuvwxyz0123456789"); n != 39 {
		t.Fatalf("the sentence drew %d of its 39 long words", n)
	}
}

func TestTourRefusedWholeWithReasons(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	for _, c := range []struct{ name, text, want string }{
		{"missing file", "# T\n\na\npkg/nope.go:1-2\n", "missing"},
		{"past the end", "# T\n\na\npkg/c.go:2-3\n\nb\npkg/c.go:8-12\n", "pkg/c.go:8-12: the file has"},
		{"overlap", "# T\n\na\npkg/c.go:2-4\n\nb\npkg/c.go:4-5\n", "overlaps"},
		{"repeat", "# T\n\na\npkg/c.go:2-4\n\nb\npkg/c.go:2-4\n", "repeats"},
	} {
		_, err := x.show(t, tourOf(t, x, c.text))
		if !errors.Is(err, wire.ErrNotFound) && !errors.Is(err, wire.ErrBadRequest) || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "nothing was shown") {
			t.Fatalf("%s: %v", c.name, err)
		}
		if x.l.W.Multibuffer() != nil {
			t.Fatalf("%s: a tour was shown in part", c.name)
		}
	}
	// the editor checks the limits itself: the parts are untrusted
	r := tourOf(t, x, "# T\n\na\npkg/c.go:1-1\n")
	for i := 0; i < wire.TourMaxStops; i++ {
		r.Tour = append(r.Tour, wire.TourPart{Text: "more", Stop: &wire.Ref{Path: filepath.Join(x.root, "pkg/d.go"), Lines: &wire.LineRange{From: i + 1, To: i + 1}}})
	}
	if _, err := x.show(t, r); !errors.Is(err, wire.ErrBadRequest) || !strings.Contains(err.Error(), "13 stops (limit 12)") {
		t.Fatal(err)
	}
	if _, err := x.show(t, wire.ShowRequest{Kind: wire.ShowTour, Tour: r.Tour[:1]}); !errors.Is(err, wire.ErrBadRequest) || !strings.Contains(err.Error(), "no title") {
		t.Fatal(err)
	}
	if x.l.W.Multibuffer() != nil {
		t.Fatal("a refused tour was shown")
	}
	// adjacent stops in one file are two stops
	if _, err := x.show(t, tourOf(t, x, "# T\n\na\npkg/c.go:2-3\nb\npkg/c.go:4-5\n")); err != nil {
		t.Fatal(err)
	}
	x.waitMB(t, "c line 2", "c line 5")
}

func TestTourStopKeepsPlaceUnderEditsAndUndo(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	if _, err := x.show(t, tourOf(t, x, tourText)); err != nil {
		t.Fatal(err)
	}
	x.waitMB(t, "c line 2", "d line 4")
	x.s.frame()
	// the caret is at the start of stop 1 (c.go line 2): two new lines there
	x.s.typ("new one\nnew two\n")
	d := x.waitMB(t, "4\tc line 2", "8\tc line 6", "9\tc line 7")
	if !strings.Contains(d, "item: 2 of 3 And here, further down, c ends.") {
		t.Fatalf("stop 2 lost its sentence:\n%s", d)
	}
	if i, j := strings.Index(d, "item: 2 of 3"), strings.Index(d, "8\tc line 6"); i < 0 || j < i {
		t.Fatalf("stop 2's lines are not under its sentence:\n%s", d)
	}
	for range 4 {
		x.s.chord('z', 0)
		x.s.frame()
	}
	d = x.waitMB(t, "6\tc line 6", "7\tc line 7")
	if strings.Contains(d, "new one") {
		t.Fatalf("undo left the edit:\n%s", d)
	}
}

func TestTourReplacedBySameTitleAndApartFromShow(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	if _, err := x.show(t, tourOf(t, x, tourText)); err != nil {
		t.Fatal(err)
	}
	x.waitMB(t, "d line 4")
	w, h := x.l.W, x.s.h
	p := w.listResults()
	x.s.frame()
	if err := w.MultibufferGoTo(h, "d line 4"); err != nil { // the caret in stop 3
		t.Fatal(err)
	}
	if !caretIn(p, "pkg/d.go:4") {
		t.Fatal("the caret is not in stop 3")
	}
	again := strings.Replace(tourText, "pkg/c.go:6-7", "pkg/b.go:1-2", 1)
	if _, err := x.show(t, tourOf(t, x, again)); err != nil {
		t.Fatal(err)
	}
	d := x.waitMB(t, "d line 4") // the rows in view: the caret's stop
	if len(w.results()) != 1 || w.listResults() != p || p.n != 3 || p.xs[1].spec != "pkg/b.go:1-2" {
		t.Fatalf("not replaced in its tab: %d results\n%s", len(w.results()), d)
	}
	if !caretIn(p, "pkg/d.go:4") {
		t.Fatal("the caret left stop 3 (still shown)")
	}
	// dt show --refs with the same title is another tab, and no tour
	if _, err := x.show(t, wire.ShowRequest{Kind: wire.ShowRefs, Title: "How c reaches d", Refs: []wire.Ref{ref(t, "pkg/c.go:1"), ref(t, "pkg/d.go:1")}}); err != nil {
		t.Fatal(err)
	}
	if len(w.results()) != 2 || w.listResults().by == byTour {
		t.Fatalf("%d results tabs", len(w.results()))
	}
	// the item keys in a results tab, a tour's too, do what they did: nothing
	if w.Run(h, CmdItemNext) {
		t.Fatal("the item key was taken in a plain results tab")
	}
	for _, v := range w.sides[w.whereIs(w.resultsTab(p))].tabs {
		if v.res == p {
			w.setCur(w.whereIs(v), v)
		}
	}
	w.focusSide(h, w.whereIs(w.resultsTab(p)))
	if w.focusedResults() != p || w.Run(h, CmdItemNext) || w.Run(h, CmdItemPrevious) {
		t.Fatal("the item keys were taken in a tour tab (stepping is not in landing 1)")
	}
}

func TestTourOneLineFileAndUnsavedEditsAbove(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	if err := os.WriteFile(filepath.Join(x.root, "pkg", "one.go"), []byte("only line"), 0o644); err != nil {
		t.Fatal(err)
	}
	// c.go open with unsaved lines above the stop: the stop names the
	// disk's lines, mapped through the edits (as dt show --refs)
	if err := x.l.W.Open(x.s.h, "pkg/c.go", &wire.LineRange{From: 1, To: 1}); err != nil {
		t.Fatal(err)
	}
	x.s.settle()
	x.s.typ("added above\n")
	if _, err := x.show(t, tourOf(t, x, "# T\n\nthe one line\npkg/one.go:1-1\n\nc\npkg/c.go:5-5\n")); err != nil {
		t.Fatal(err)
	}
	d := x.waitMB(t, "only line", "6\tc line 5")
	if strings.Contains(d, "c line 4") {
		t.Fatalf("the stop slid onto the line above:\n%s", d)
	}
}

func TestTourStopFollowsAnAgentWriteOnDisk(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	if _, err := x.show(t, tourOf(t, x, tourText)); err != nil {
		t.Fatal(err)
	}
	x.waitMB(t, "6\tc line 6")
	c := filepath.Join(x.root, "pkg", "c.go")
	old, _ := os.ReadFile(c)
	if err := os.WriteFile(c, append([]byte("agent one\nagent two\n"), old...), 0o644); err != nil {
		t.Fatal(err)
	}
	d := x.waitMB(t, "8\tc line 6", "9\tc line 7")
	if i, j := strings.Index(d, "item: 2 of 3 And here"), strings.Index(d, "8\tc line 6"); i < 0 || j < i || strings.Contains(d, "agent one") {
		t.Fatalf("stop 2 did not keep its place and sentence:\n%s", d)
	}
}
