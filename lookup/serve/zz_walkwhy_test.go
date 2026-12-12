package serve

// Why a definition click walked first, in words: the last note of its
// answer ("walked: <why>"; a fast answer adds none), after any note it has.

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

// whyGopls answers locs ("path:line:col", root-relative); asIs, when set,
// is DefinitionAsIs's error; git: a .git appears in sub/ first (Changed).
type whyGopls struct {
	root string
	locs []lookup.Loc
	asIs error
	git  bool
}

func (g *whyGopls) Definition(context.Context, lookup.Loc, *workspace.Snapshot) (lookup.Answer, error) {
	if g.git {
		os.MkdirAll(filepath.Join(g.root, "sub", ".git"), 0o755)
	}
	var a lookup.Answer
	for _, l := range g.locs {
		l.Path = filepath.Join(g.root, filepath.FromSlash(l.Path))
		a.Locs = append(a.Locs, l)
	}
	return a, nil
}

func (g *whyGopls) DefinitionAsIs(ctx context.Context, at lookup.Loc, snap *workspace.Snapshot) (lookup.Answer, error) {
	if g.asIs != nil {
		return lookup.Answer{}, g.asIs
	}
	return g.Definition(ctx, at, snap)
}

func (g *whyGopls) References(context.Context, lookup.Loc, *workspace.Snapshot) (lookup.Answer, error) {
	return lookup.Answer{}, lookup.ErrOff
}

const (
	whyA = "package p\n\nvar _ = Two\n"
	whyD = "package p\n\nimport \"fmt\"\n\nvar _ = fmt.Sprint\n"
)

func whyRepo(t *testing.T) (string, *workspace.Workspace) {
	t.Helper()
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for n, s := range map[string]string{"a.go": whyA, "b.go": "package p\n\nvar Two = 1\n", "sub/c.go": "package p\n\nvar Two = 2\n", "d.go": whyD} {
		p := filepath.Join(top, filepath.FromSlash(n))
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := testgit.Command("", "init", "-q", top).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	ws, err := workspace.Open(context.Background(), top)
	if err != nil {
		t.Fatal(err)
	}
	return top, ws
}

// walkWords are the reasons this landing says, exactly (to-host 2026-12-08).
var walkWords = []string{"walked: gopls not running", "walked: gopls loading", "walked: unsaved buffer",
	"walked: several places", "walked: package name", "walked: gopls elsewhere", "walked: other"}

// dropWhy is notes without a walk's reason, last when there is one (an
// answer with no layer has none); a note that only looks like one fails;
// nil if none is left and like (the plain walk's notes) is nil.
func dropWhy(t *testing.T, notes, like []string) []string {
	t.Helper()
	for _, n := range notes {
		if strings.HasPrefix(n, lookup.NoteWalked) && (n != notes[len(notes)-1] || !slices.Contains(walkWords, n)) {
			t.Fatalf("a walk's note not one of the words, or not last: %q", notes)
		}
	}
	if len(notes) == 0 || !slices.Contains(walkWords, notes[len(notes)-1]) {
		return notes
	}
	if len(notes) == 1 && like == nil {
		return nil
	}
	return notes[:len(notes)-1]
}

func lastNote(notes []string) string {
	if len(notes) == 0 {
		return ""
	}
	return notes[len(notes)-1]
}

// Every walk-first branch of the service names its reason, last; a fast
// click adds none; the jump is the plain walk's (the words aside).
func TestWalkWhyService(t *testing.T) {
	top, ws := whyRepo(t)
	g := &whyGopls{root: top}
	svc := lookup.New(ws, g).(lookup.Fast)
	at := func(path string, line, col int, name string) lookup.Request {
		return lookup.Request{Kind: lookup.KindDef, Pos: &lookup.Pos{Path: path, Line: line, Col: col}, Name: name, Budget: time.Minute}
	}
	b := []lookup.Loc{{Path: "b.go", Line: 3, Col: 5}}
	for i, c := range []struct {
		want   string // "": fast, no note
		req    lookup.Request
		locs   []lookup.Loc
		before func()
	}{
		{"", at("a.go", 3, 9, "Two"), b, nil}, // no walk yet: walked now, then as after any
		{"", at("a.go", 3, 9, "Two"), b, nil},
		{"walked: several places", at("a.go", 3, 9, "Two"), []lookup.Loc{b[0], {Path: "sub/c.go", Line: 3, Col: 5}}, nil},
		{"walked: other", at("d.go", 5, 9, "fmt"), []lookup.Loc{{Path: "d.go", Line: 3, Col: 8}}, nil}, // a package name: not proved yet
		// another unsaved buffer: walk-first, not by name, gopls's answer drops the gopls word (zz_byname_loading_test.go)
		{"walked: unsaved buffer", func() lookup.Request { r := at("a.go", 3, 9, "Two"); r.Dirty = map[string]int64{"a.go": 1}; return r }(), b, nil},
		{"walked: other", at(filepath.Join(t.TempDir(), "x.go"), 1, 1, "X"), b, nil},                                           // outside the worktree
		{"walked: other", at("a.go", 3, 9, "Two"), []lookup.Loc{{Path: "sub/c.go", Line: 3, Col: 5}}, func() { g.git = true }}, // changed during the ask
		{"walked: other", at("a.go", 3, 9, "Two"), b, func() { os.WriteFile(filepath.Join(top, "a.go"), []byte(whyA+"\n"), 0o644) }},
	} {
		g.locs, g.asIs, g.git = c.locs, nil, false
		os.RemoveAll(filepath.Join(top, "sub", ".git"))
		if i > 0 { // the first: no walk yet
			if _, err := ws.Refresh(context.Background()); err != nil { // a Last
				t.Fatal(err)
			}
		}
		if c.before != nil {
			c.before()
		}
		res, conf, err := svc.LookupFast(context.Background(), c.req)
		if err != nil {
			t.Fatalf("%d %s: %v", i, c.want, err)
		}
		got := lastNote(res.Notes)
		if len(got) >= len(lookup.NoteWalked) && got[:len(lookup.NoteWalked)] != lookup.NoteWalked {
			got = ""
		}
		if got != c.want || (conf != nil) != (c.want == "") {
			t.Fatalf("%d %s: last note %q (confirm %v), notes %q", i, c.want, got, conf != nil, res.Notes)
		}
		if c.req.Name == "fmt" && res.Notes[0] == c.want {
			t.Fatalf("the stale-hits note is not first: %q", res.Notes)
		}
		if c.want == "" || c.before != nil && g.git {
			continue
		}
		plain, err := svc.Lookup(context.Background(), c.req) // the same answer, the word aside
		if err != nil {
			t.Fatal(err)
		}
		if !sameButWhy(res, plain) {
			t.Fatalf("%d %s: not the plain walk's answer\n got  %+v\n want %+v", i, c.want, res, plain)
		}
	}
}

// sameButWhy: the walked answer res is the plain walk's, with the why last.
func sameButWhy(res, plain *lookup.Result) bool {
	if len(res.Hits) != len(plain.Hits) || len(res.Notes) != len(plain.Notes)+1 || res.Fallback != plain.Fallback || res.Stale != plain.Stale {
		return false
	}
	for i := range plain.Notes {
		if res.Notes[i] != plain.Notes[i] {
			return false
		}
	}
	for i := range res.Hits {
		if res.Hits[i].Path != plain.Hits[i].Path || res.Hits[i].Line != plain.Hits[i].Line || res.Hits[i].Col != plain.Hits[i].Col || res.Hits[i].Stale != plain.Hits[i].Stale {
			return false
		}
	}
	return true
}

// afWindowNoted is afWindow whose feed adds note to every answer (as an
// unfed-files note would).
func afWindowNoted(t *testing.T, note string) *revmapWin {
	t.Helper()
	r := revmapWindow(t, "a.go", map[string]string{"a.go": afUse, "b.go": afDef})
	ws, err := workspace.Open(context.Background(), r.top)
	if err != nil {
		t.Fatal(err)
	}
	f := &feed{bufs: ui.NewControl(r.l.W, wire.NewHub(nil)).Unsaved, ov: &fakeOv{}, root: r.top}
	sync := func() (map[string]int64, []string) {
		d, notes := f.sync()
		return d, append(notes, note)
	}
	r.l.W.SetDefFast(defFastFunc(lookupwire.New(lookup.New(ws, diskGopls{r.top}), sync).(lookupwire.Fast), context.Background()))
	return r
}

// On the strip, after the place: a walk's reason when it is the answer's
// only note; a note already there keeps the place and the reason is
// counted; a fast jump shows what it always showed.
func TestWalkWhyOnTheStrip(t *testing.T) {
	r := afWindow(t, nil)
	if msg := r.def(); msg != "definition of Helper: b.go:3" { // no walk yet: walked now, then as after any
		t.Fatalf("first click: strip %q", msg)
	}
	r.onDef()
	if msg := r.def(); msg != "definition of Helper: b.go:3" {
		t.Fatalf("fast click: strip %q", msg)
	}
	r.onDef()
	n := afWindowNoted(t, "2 Go files not fed")
	if msg := n.def(); msg != "definition of Helper: b.go:3 · 2 Go files not fed" {
		t.Fatalf("first click, another note: strip %q", msg)
	}
	n.onDef()
	if msg := n.def(); msg != "definition of Helper: b.go:3 · 2 Go files not fed" {
		t.Fatalf("fast click, another note: strip %q", msg)
	}
	// a walk forced (the asked file edited and saved since the last walk): its
	// reason the only note, or counted after one already there
	for _, c := range []struct {
		w    *revmapWin
		want string
	}{{r, "definition of Helper: b.go:3 · walked: other"}, {n, "definition of Helper: b.go:3 · 2 Go files not fed (+1 notes)"}} {
		c.w.open("a.go")
		c.w.edit("func use()", "func usf()")
		c.w.key("cmd-S")
		c.w.until("a.go saved", func() bool {
			b, _ := os.ReadFile(filepath.Join(c.w.top, "a.go"))
			return strings.Contains(string(b), "usf") && !c.w.l.W.Busy()
		})
		if msg := c.w.def(); msg != c.want {
			t.Fatalf("walked: strip %q, want %q", msg, c.want)
		}
	}
}

// Real gopls: the front's reasons for not asking as is. gopls stopped
// after the last walk: answered by name, plain "by name", no confirm; a walk gopls was not fed
// (a search's) since: "other" (no file-changed word: it was not proved).
func TestWalkWhyFrontReasons(t *testing.T) {
	r := newFastRepo(t, map[string]string{"go.mod": afMod,
		"a.go": "package p\n\nvar _ = Alpha\n",
		"b.go": "package p\n\nvar Alpha = 1\n",
		"c.go": "package p\n"})
	r.warm("a.go", 3, 9, "Alpha", "b.go:3")
	r.h.StopNow()
	if v, c := r.fast("a.go", 3, 9, "Alpha"); c != nil || strings.HasPrefix(lastNote(v.Notes), lookup.NoteWalked) || hitsOf(v) != "b.go:3" || v.Fallback != lookup.NoteByName {
		t.Fatalf("stopped: confirm %v, hits %q, notes %q", c != nil, hitsOf(v), v.Notes)
	}
	r.warm("a.go", 3, 9, "Alpha", "b.go:3")
	r.put("c.go", "package p\n\nvar Gamma = 3\n")
	if _, err := r.ws.Refresh(context.Background()); err != nil { // a walk not sent to gopls
		t.Fatal(err)
	}
	if v, c := r.fast("a.go", 3, 9, "Alpha"); c != nil || lastNote(v.Notes) != "walked: other" || hitsOf(v) != "b.go:3" {
		t.Fatalf("unfed walk: confirm %v, hits %q, notes %q", c != nil, hitsOf(v), v.Notes)
	}
}
