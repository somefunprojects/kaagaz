package ui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/internal/loadbudget"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/wire"
)

// Search across files (finding-things job 3): one test or more per promise.

// fakeSearch answers searches as the test says; a query in gate waits for
// its channel (or the request's end).
type fakeSearch struct {
	mu    sync.Mutex
	asked []wire.SearchRequest
	res   map[string]wire.LookupResult
	err   error
	gate  map[string]chan struct{}
}

func (f *fakeSearch) search(ctx context.Context, r wire.SearchRequest) (wire.LookupResult, error) {
	f.mu.Lock()
	f.asked = append(f.asked, r)
	res, err, g := f.res[r.Pattern], f.err, f.gate[r.Pattern]
	f.mu.Unlock()
	if g != nil {
		select {
		case <-g:
		case <-ctx.Done():
			return wire.LookupResult{}, ctx.Err()
		}
	}
	return res, err
}

const searchA = "alpha beta\ngamma beta\nbeta delta\n"

func newSearch(t *testing.T) (*Workspace, *surface, *fakeSearch) {
	return newSearchIn(t, map[string]string{"a.go": searchA, "b.go": "beta one\nbeta two\n"})
}

// newSearchIn is a workspace on disk (Show checks files there) with a.go
// open and a fake search.
func newSearchIn(t *testing.T, files map[string]string) (*Workspace, *surface, *fakeSearch) {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	if _, err := NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	l, err := OpenLoop(LoopOptions{Root: root, StateDir: filepath.Join(dir, "state"), Open: "a.go", Font: testFont(), Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := newSurface(t, l.W)
	s.c.keep = true
	s.settle()
	f := &fakeSearch{res: map[string]wire.LookupResult{}, gate: map[string]chan struct{}{}}
	NewControl(l.W, wire.NewHub(nil)).SetSearch(f.search)
	return l.W, s, f
}

func hits(stale, ext bool, paths ...string) wire.LookupResult {
	g := wire.HitGroup{Group: "code"}
	for _, p := range paths {
		path, line, _ := strings.Cut(p, ":")
		var n int
		fmt.Sscan(line, &n)
		g.Hits = append(g.Hits, wire.LookupHit{Path: path, Line: n, Col: 1})
	}
	if stale {
		g.Hits = append(g.Hits, wire.LookupHit{Path: "b.go", Line: 2, Stale: true})
	}
	if ext {
		g.Hits = append(g.Hits, wire.LookupHit{Path: "/usr/lib/x.go", Line: 1, External: true})
	}
	g.Count = len(g.Hits)
	return wire.LookupResult{Layer: wire.LayerIndex, Groups: []wire.HitGroup{g}}
}

func (s *surface) search() { s.chord('f', port.ModShift) }

// boxSays is what the slot says now.
func boxSays(w *Workspace) string {
	if w.inp == nil {
		return "<closed>"
	}
	t, _ := w.findSay()
	return t
}

// 1: cmd-shift-F opens the box seeded from a one-line selection, else the
// last search text, selected; again, its text selected.
func TestSearchOpensSeeded(t *testing.T) {
	w, s, _ := newSearch(t)
	w.cur.ed.SelectRange(s.h, 6, 10)
	s.search()
	s.frame()
	if w.inp == nil || w.inp.kind != inputSearch || w.inp.ed.Text() != "beta" || w.Focus() != "search" || w.CaretIn() != "search" {
		t.Fatalf("box %v focus %q", w.inp, w.Focus())
	}
	w.inp.ed.SelectRange(s.h, 1, 1)
	s.search()
	if r := w.inp.ed.Selections().Main(); r.From() != 0 || r.To() != 4 {
		t.Fatalf("again: selection %v", r)
	}
	s.typ("gam")
	s.press(port.KeyEscape, 0)
	w.cur.ed.SelectRange(s.h, 0, 15) // two lines: the last text
	s.search()
	if r := w.inp.ed.Selections().Main(); w.inp.ed.Text() != "gam" || r.To() != 3 {
		t.Fatalf("seeded %q %v", w.inp.ed.Text(), r)
	}
	// cmd-F opens find in its place, and back
	s.chord('f', 0)
	if w.inp.kind != inputFind || w.inp.search != nil {
		t.Fatal("cmd-F in the search box did not open find")
	}
}

// 2: enter asks the search (literal, the case rule of find) and opens the
// hits as dt search --show does, with its words for dropped hits.
func TestSearchOpensTheHits(t *testing.T) {
	w, s, f := newSearch(t)
	f.res["beta"] = hits(true, true, "a.go:1", "a.go:2", "b.go:1")
	s.search()
	s.typ("beta")
	s.press(port.KeyEnter, 0)
	if got := boxSays(w); got != "searching…" {
		t.Fatalf("box says %q", got)
	}
	s.settle()
	if w.inp != nil || w.listResults() == nil {
		t.Fatalf("box open %v, multibuffer %v: %q", w.inp != nil, w.listResults() != nil, w.Message())
	}
	d := w.MultibufferDump()
	for _, n := range []string{"a.go", "b.go", "alpha beta", "beta one"} {
		if !strings.Contains(d, n) {
			t.Fatalf("multibuffer lacks %q:\n%s", n, d)
		}
	}
	want := "3 places with “beta” shown in a multibuffer · 2 hits not shown: 1 outside the workspace, 1 stale"
	if w.Message() != want {
		t.Fatalf("said %q", w.Message())
	}
	s.search()
	s.typ("Beta")
	s.press(port.KeyEnter, 0)
	s.settle()
	if len(f.asked) != 2 || !f.asked[0].IgnoreCase || f.asked[1].IgnoreCase || f.asked[1].Regexp || f.asked[0].Limit != 0 {
		t.Fatalf("asked %+v", f.asked)
	}
}

// Over 500 places: the first 500 are asked to open, said in dt's words
// (the show is recorded here; TestSearchFiveHundredOpenFast builds 500).
func TestSearchOverTheCap(t *testing.T) {
	w, s, f := newSearch(t)
	var ps []string
	for i := range 520 {
		ps = append(ps, fmt.Sprintf("a.go:%d", i+1))
	}
	f.res["x"] = hits(false, false, ps...)
	var asked []wire.ShowRequest
	w.searchSvc.Store(&searchSvc{f.search, func(_ context.Context, r wire.ShowRequest) (wire.ViewInfo, error) {
		asked = append(asked, r)
		return wire.ViewInfo{Kind: wire.ShowRefs, Refs: make([]wire.Resolved, len(r.Refs))}, nil
	}})
	s.search()
	s.typ("x")
	s.press(port.KeyEnter, 0)
	s.settle()
	if w.Message() != "500 places with “x” shown in a multibuffer · showing first 500 of 520" || len(asked) != 1 ||
		len(asked[0].Refs) != 500 || asked[0].Kind != wire.ShowRefs || asked[0].Refs[499].String() != "a.go:500" {
		t.Fatalf("said %q, asked %d", w.Message(), len(asked))
	}
}

// One place: its file, as dt search --show opens one.
func TestSearchOnePlace(t *testing.T) {
	w, s, f := newSearch(t)
	f.res["two"] = hits(false, false, "b.go:2")
	s.search()
	s.typ("two")
	s.press(port.KeyEnter, 0)
	s.settle()
	if w.inp != nil || w.cur.path != "b.go" || w.Message() != "1 place with “two”: b.go:2" {
		t.Fatalf("shown %s, said %q", w.cur.path, w.Message())
	}
}

// 3: no hits, nothing showable, no engine, the engine not ready or
// failing: the box says so and stays open; nothing opens.
func TestSearchSaysWhyNothing(t *testing.T) {
	w, s, f := newSearch(t)
	f.res["zzz"] = wire.LookupResult{Layer: wire.LayerIndex}
	f.res["unsaved"] = hits(true, false)
	f.res["unsaved"] = wire.LookupResult{Layer: wire.LayerIndex, Groups: f.res["unsaved"].Groups, Stale: true,
		Notes: []string{"1 unsaved files not searched (the index reads disk)"}}
	f.res["wait"] = wire.LookupResult{Fallback: "the index is still loading"}
	for _, c := range [][2]string{
		{"", "type the text to search for"},
		{"unsaved", "nothing to show for “unsaved” · 1 hits not shown: 0 outside the workspace, 1 stale · stale: not proved fresh · 1 unsaved files not searched (the index reads disk)"},
		{"wait", "search unavailable: the index is still loading"},
		{"zzz", "no matches for “zzz”"},
	} {
		q, want := c[0], c[1]
		s.search()
		s.press(port.KeyBackspace, 0)
		s.typ(q)
		s.press(port.KeyEnter, 0)
		s.settle()
		if got := boxSays(w); got != want || w.listResults() != nil || w.Focus() != "search" {
			t.Fatalf("%q: box says %q, multibuffer %v", q, got, w.listResults() != nil)
		}
	}
	f.err = errors.New("index: broken")
	s.press(port.KeyEnter, 0)
	if s.settle(); boxSays(w) != "search failed: index: broken" {
		t.Fatalf("box says %q", boxSays(w))
	}
	NewControl(w, wire.NewHub(nil)).SetSearch(nil)
	s.press(port.KeyEnter, 0)
	if s.settle(); !strings.HasPrefix(boxSays(w), "Search unavailable") {
		t.Fatalf("box says %q", boxSays(w))
	}
}

// 4: esc, a newer enter, cmd-F, a tab switch: the search in flight opens
// nothing, whenever it answers.
func TestSearchCancelled(t *testing.T) {
	w, s, f := newSearch(t)
	f.res["beta"] = hits(false, false, "a.go:1", "b.go:1")
	f.res["two"] = hits(false, false, "b.go:2", "a.go:3")
	for _, then := range []func(){
		func() { s.press(port.KeyEscape, 0) },
		func() { s.chord('f', 0) },
		func() { s.open("b.go") },
		func() { s.press(port.KeyF12, 0) }, // another command (F12, the definition)
	} {
		f.gate["beta"] = make(chan struct{})
		s.open("a.go")
		s.search()
		s.typ("beta")
		s.press(port.KeyEnter, 0)
		then()
		close(f.gate["beta"])
		s.settle()
		if w.listResults() != nil || (w.inp != nil && w.inp.kind == inputSearch) || strings.Contains(w.Message(), "places") {
			t.Fatalf("opened after it was left: mb %v, said %q", w.listResults() != nil, w.Message())
		}
		if w.inp != nil {
			s.press(port.KeyEscape, 0)
		}
	}
	// a newer enter replaces the older search
	f.gate["beta"] = make(chan struct{})
	s.search()
	s.typ("beta")
	s.press(port.KeyEnter, 0)
	s.search()
	s.typ("two")
	s.press(port.KeyEnter, 0)
	s.settle()
	close(f.gate["beta"])
	s.settle()
	if w.listResults() == nil || !strings.Contains(w.Message(), "“two”") || !strings.Contains(w.MultibufferDump(), "beta two") {
		t.Fatalf("said %q", w.Message())
	}
}

// esc after the hits were asked to open but before the window took them
// in: nothing opens (Control.do runs no job whose caller gave up).
func TestSearchEscBeforeTheOpenLands(t *testing.T) {
	w, s, f := newSearch(t)
	f.res["beta"] = hits(false, false, "a.go:1", "b.go:1")
	s.search()
	s.typ("beta")
	s.press(port.KeyEnter, 0)
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		w.mu.Lock()
		n := len(w.jobs)
		w.mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the open never queued")
		}
	}
	s.press(port.KeyEscape, 0)
	s.settle()
	if w.listResults() != nil {
		t.Fatalf("a multibuffer opened after esc: %q", w.Message())
	}
}

// The comment box: cmd-shift-F keeps its words as a draft; opening the
// comment box closes the search and its answer opens nothing.
func TestSearchAndComposer(t *testing.T) {
	w, s, f := newSearch(t)
	w.cur.ed.SelectRange(s.h, 0, 0)
	s.frame()
	s.chord('k', 0)
	s.typ("my words")
	s.search()
	if w.Composing() || w.inp == nil || w.Summary().Drafts != 1 {
		t.Fatalf("composing %v box %v drafts %d", w.Composing(), w.inp != nil, w.Summary().Drafts)
	}
	f.gate["beta"] = make(chan struct{})
	f.res["beta"] = hits(false, false, "a.go:1", "b.go:1")
	s.typ("beta")
	s.press(port.KeyEnter, 0)
	w.commentHere(s.h, w.cur, w.cur.ed.TextView(), 0, 5, 0)
	close(f.gate["beta"])
	s.settle()
	if w.inp != nil || !w.Composing() || w.listResults() != nil {
		t.Fatalf("box %v composing %v mb %v", w.inp != nil, w.Composing(), w.listResults() != nil)
	}
}

// The box at 320 px and size 32 while searching: the header stays, the
// field keeps find's least room, the line is painted.
func TestSearchNarrowAndBig(t *testing.T) {
	w, s, f := newSearch(t)
	f.gate["beta"] = make(chan struct{})
	defer close(f.gate["beta"])
	s.search()
	s.typ("beta")
	s.press(port.KeyEnter, 0)
	for _, size := range []float32{13, 32} {
		w.codeSize = size
		for _, width := range []float32{1100, 320} {
			s.size.X = width
			s.frame()
			b, tx := w.lay.inputBox, w.lay.inputText
			if tx.Dx() < min(2*w.th.Space.Side, b.Dx()-2*w.th.Space.Pad)-2*w.th.Space.Unit-1 {
				t.Fatalf("size %v width %v: box %v text %v", size, width, b, tx) // find's rule: the field gives way to 2 sides
			}
			if painted := strings.Join(s.c.texts, "|"); size == 13 && !strings.Contains(painted, "searching…") {
				t.Fatalf("width %v: the box's line is not painted whole: %q", width, painted)
			}
			if painted := strings.Join(s.c.texts, "|"); !strings.Contains(painted, "a.go") {
				t.Fatalf("size %v width %v: the file name went: %q", size, width, painted)
			}
		}
	}
}

// An agent's open that switches the tab under the box, run in the same
// drain just before the hits' open: the box closes first (show settles
// focus, hostInput), nothing opens.
func TestSearchTabSwitchedByAJobFirst(t *testing.T) {
	w, s, f := newSearch(t)
	f.res["beta"] = hits(false, false, "a.go:1", "b.go:1")
	s.open("b.go")
	s.open("a.go")
	f.gate["beta"] = make(chan struct{})
	s.search()
	s.typ("beta")
	svc, asked := w.searchSvc.Load(), make(chan struct{})
	w.searchSvc.Store(&searchSvc{svc.ask, func(ctx context.Context, r wire.ShowRequest) (wire.ViewInfo, error) {
		close(asked)
		return svc.show(ctx, r)
	}})
	s.press(port.KeyEnter, 0)
	w.post(func(port.Host) { w.show(w.tabs["b.go"]) })
	close(f.gate["beta"])
	<-asked
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		w.mu.Lock()
		n := len(w.jobs)
		w.mu.Unlock()
		if n > 1 {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the open never queued")
		}
	}
	s.settle()
	if w.listResults() != nil || w.cur.path != "b.go" {
		t.Fatalf("a multibuffer opened after the box closed: %q", w.Message())
	}
}

// 500 places open in well under a second (find-3: the edge rows counted
// every item's window against every other's, each walking the items above:
// n³, ~26 s for 500). Together and every 10th line, one file and 50.
func TestSearchFiveHundredOpenFast(t *testing.T) {
	loadbudget.Watch(t)
	for _, c := range []struct {
		files, step int
	}{{1, 1}, {1, 10}, {50, 1}, {50, 10}} {
		per := 500 / c.files
		files := map[string]string{"a.go": "x\n"}
		var ps []string
		for f := range c.files {
			var b strings.Builder
			for i := range per * c.step {
				fmt.Fprintf(&b, "x %d %d\n", f, i) // no two files alike (one blob each)
			}
			name := fmt.Sprintf("f%02d.go", f)
			files[name] = b.String()
			for i := range per {
				ps = append(ps, fmt.Sprintf("%s:%d", name, c.step*i+1))
			}
		}
		w, s, f := newSearchIn(t, files)
		f.res["x"] = hits(false, false, ps...)
		s.search()
		s.typ("x")
		s.press(port.KeyEnter, 0)
		var slowest time.Duration
		for end := time.Now().Add(60 * time.Second); w.listResults() == nil || w.Busy(); time.Sleep(time.Millisecond) {
			t0 := time.Now()
			s.frame()
			slowest = max(slowest, time.Since(t0))
			if time.Now().After(end) {
				t.Fatalf("%+v: not open after 60 s", c)
			}
		}
		t0 := time.Now()
		s.frame()
		t.Logf("%+v: slowest frame %v, next %v: %q", c, slowest, time.Since(t0), w.Message())
		if slowest > loadbudget.Budget(500*time.Millisecond) || // measured 35-210 ms (the rest: an editor per excerpt, view.detectIndent of the whole file each)
			!strings.HasPrefix(w.Message(), "500 places") {
			t.Fatalf("%+v: slowest frame %v: %q", c, slowest, w.Message())
		}
	}
}

// Non-ASCII and whitespace-only text is asked as typed (literal); the case
// rule is find's (unicode.IsUpper); what is said is escaped.
func TestSearchTextAsTyped(t *testing.T) {
	w, s, f := newSearch(t)
	for _, c := range []struct {
		q     string
		icase bool
		says  string
	}{
		{"ünï", true, "no matches for “ünï”"},
		{"Ünï", false, "no matches for “Ünï”"},
		{"日本", true, "no matches for “日本”"},
		{"   ", true, "no matches for “   ”"},
		{"a‮b", true, "no matches for “a\\u{202e}b”"},
	} {
		f.res[c.q] = wire.LookupResult{Layer: wire.LayerIndex}
		s.search()
		s.press(port.KeyBackspace, 0)
		s.typ(c.q)
		s.press(port.KeyEnter, 0)
		s.settle()
		r := f.asked[len(f.asked)-1]
		if r.Pattern != c.q || r.IgnoreCase != c.icase || r.Regexp || boxSays(w) != c.says {
			t.Fatalf("%q: asked %+v, box says %q", c.q, r, boxSays(w))
		}
	}
}

// A host that keeps cmd-shift-F: the keymap drops it (Unbound names the
// command), and the key opens nothing and types nothing.
func TestSearchHostKeepsTheKey(t *testing.T) {
	k, _ := ParseKey("cmd-shift-F")
	km, err := HostKeymap(PresetJetBrains, nil, []port.Stroke{k})
	if err != nil || km.Command(k) != "" || !strings.Contains(strings.Join(km.Unbound(), " "), CmdSearch) {
		t.Fatalf("err %v, runs %q, unbound %v", err, km.Command(k), km.Unbound())
	}
	w, _, s := newMemWorkspace(t, map[string]string{"a.go": searchA}, "a.go", func(c *Config) { c.Keys = &km })
	s.settle()
	s.search()
	s.frame()
	if w.inp != nil || w.Text() != searchA || w.Focus() != "file" {
		t.Fatalf("box %v focus %q text %q", w.inp != nil, w.Focus(), w.Text())
	}
}

// Next and previous match in the search box: the box stays as it is and
// the strip says the keys are find's; in find they step (find's tests).
// Esc, then cmd-G: find again on the last find query.
func TestSearchFindKeysInTheBox(t *testing.T) {
	w, s, _ := newSearch(t)
	s.chord('f', 0)
	s.typ("beta")
	s.press(port.KeyEscape, 0)
	s.search()
	s.typ("gam")
	for _, m := range []port.Mods{0, port.ModShift} {
		s.chord('g', m)
		if w.inp == nil || w.inp.kind != inputSearch || w.inp.ed.Text() != "gam" || !strings.Contains(w.Message(), ": next match — ") {
			t.Fatalf("box %v, said %q", w.inp, w.Message())
		}
	}
	s.press(port.KeyEscape, 0)
	s.chord('g', 0)
	if w.inp == nil || w.inp.kind != inputFind || w.inp.ed.Text() != "beta" {
		t.Fatalf("find again: box %v", w.inp)
	}
}

// Every way out of a search ends its check: an engine panic says so in the
// box and nothing stays Busy; a panic in the show too.
func TestSearchCrashSaid(t *testing.T) {
	w, s, f := newSearch(t)
	w.cfg.Strict = false
	f.res["beta"] = hits(false, false, "a.go:1", "b.go:1")
	svc := w.searchSvc.Load()
	w.searchSvc.Store(&searchSvc{svc.ask, func(context.Context, wire.ShowRequest) (wire.ViewInfo, error) { panic("show: bug") }})
	s.search()
	s.typ("beta")
	s.press(port.KeyEnter, 0)
	s.settle()
	if got := boxSays(w); got != "search failed: the search engine crashed (logged)" || w.listResults() != nil {
		t.Fatalf("box says %q, mb %v", got, w.listResults() != nil)
	}
	// cancelled, then crashed: nothing said, nothing Busy
	w.searchSvc.Store(&searchSvc{func(ctx context.Context, _ wire.SearchRequest) (wire.LookupResult, error) {
		<-ctx.Done()
		panic("index: bug")
	}, svc.show})
	s.press(port.KeyEnter, 0)
	s.press(port.KeyEscape, 0)
	s.settle()
	if w.inp != nil || w.Busy() || strings.Contains(w.Message(), "crashed") {
		t.Fatalf("box %v busy %v said %q", w.inp != nil, w.Busy(), w.Message())
	}
}
