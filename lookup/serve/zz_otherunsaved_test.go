package serve

// Two editors of one process on one worktree (front ruling 2026-12-10, a):
// a hit counted in a file another editor has unsaved, or every hit of a
// question asked in one, is Stale and FedMoved, so the asker's editor
// refuses it as changed. Real gopls; each step is ordered by the calls
// (a feed runs exactly when its editor's question or update is made).

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/index/lookup/lookupwire"
	"github.com/somefunprojects/kaagaz/index/workspace"
	"github.com/somefunprojects/kaagaz/internal/testgit"
	"github.com/somefunprojects/kaagaz/lookup/front"
	"github.com/somefunprojects/kaagaz/ui"
	"github.com/somefunprojects/kaagaz/wire"
)

const (
	ouUse   = "package p\n\nvar _ = A{}.Do\n" // Do at 3:13
	ouTypes = "package p\n\ntype A struct{}\ntype B struct{}\n"
	ouDisk  = "package p\n\nfunc (A) Do() {}\nfunc (B) Do() {}\n\nfunc Solo() {}\n" // A.Do on line 3, Solo on 6
	// the unsaved texts: A.Do on line 4 (B.Do on 3, where the disk has A), then on line 5
	ouUnsaved = "package p\n\nfunc (B) Do() {}\nfunc (A) Do() {}\n\nfunc Solo() {}\n"
	ouOther   = "package p\n\nfunc (B) Do() {}\n\nfunc (A) Do() {}\nfunc Solo() {}\n"
)

// ouEditor is one editor of r's process on root: its lookups and feed,
// its unsaved buffers set by the test.
type ouEditor struct {
	l    lookupwire.Lookups
	f    *feed
	bufs []ui.Unsaved
}

func newOuEditor(t *testing.T, fr *front.Front, root string) *ouEditor {
	t.Helper()
	h := fr.Handle(root, front.ModeGopls, nil)
	t.Cleanup(h.Release)
	ws, err := workspace.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	e := &ouEditor{}
	e.f = &feed{bufs: func() []ui.Unsaved { return e.bufs }, ov: h, mode: h.ModeNow, root: root}
	e.l = lookupwire.NewFedTracked(offGate{lookup.New(ws, h), h}, &lookupwire.FedTracker{}, e.f.update)
	return e
}

func (e *ouEditor) unsaved(text string) {
	e.bufs = nil
	if text != "" {
		e.bufs = []ui.Unsaved{{Path: "x.go", Text: snap(text)}}
	}
	e.f.update()
}

func (e *ouEditor) def(t *testing.T, path string, line, col int, name string) wire.LookupResult {
	t.Helper()
	v, err := e.l.DefAt(context.Background(), path, line, col, name)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// marks is hitsOf with " moved" for a FedMoved hit.
func marks(v wire.LookupResult) string {
	var s []string
	for _, g := range v.Groups {
		for _, h := range g.Hits {
			m := hitsOf(wire.LookupResult{Groups: []wire.HitGroup{{Hits: []wire.LookupHit{h}}}})
			if h.Fed == lookup.FedMoved {
				m += " moved"
			}
			s = append(s, m)
		}
	}
	return strings.Join(s, " ")
}

func ouSetup(t *testing.T) (*fastRepo, *ouEditor, *ouEditor) {
	r := newFastRepo(t, map[string]string{"go.mod": afMod, "a.go": ouUse, "y.go": ouTypes, "x.go": ouDisk})
	r.warm("a.go", 3, 13, "Do", "x.go:3")
	return r, newOuEditor(t, r.fr, r.root), newOuEditor(t, r.fr, r.root)
}

func want(t *testing.T, step string, v wire.LookupResult, w string) {
	t.Helper()
	if got := marks(v); got != w {
		t.Errorf("%s: hits %q, want %q (notes %q)", step, got, w, v.Notes)
	}
}

func TestZZOtherUnsavedOneEditor(t *testing.T) {
	_, a, b := ouSetup(t)
	a.unsaved(ouUnsaved) // A unsaved, B clicks: refused as changed
	want(t, "A unsaved, B clicks", b.def(t, "a.go", 3, 13, "Do"), "x.go:4 stale moved")
	want(t, "A unsaved, A clicks (its own text)", a.def(t, "a.go", 3, 13, "Do"), "x.go:4 stale")
	want(t, "A unsaved, B clicks A in x.go (B there in A's text)", b.def(t, "x.go", 3, 7, "A"), "y.go:4 stale moved")

	v, err := b.l.At(context.Background(), lookup.KindRefs, "a.go", 3, 13, "Do") // references: x.go's refused, a.go's fresh
	if err != nil {
		t.Fatal(err)
	}
	want(t, "A unsaved, B's references", v, "a.go:3 x.go:4 stale moved")

	v, err = b.l.Def(context.Background(), wire.SymbolRequest{Name: "Solo"}) // by name: asked at the disk line, in A's text
	if err != nil {
		t.Fatal(err)
	}
	want(t, "A unsaved, B by name", v, "x.go:6 stale moved")

	a.unsaved("") // A closes without saving: the disk again
	want(t, "A closed unsaved, B clicks", b.def(t, "a.go", 3, 13, "Do"), "x.go:3")
}

func TestZZOtherUnsavedSaved(t *testing.T) {
	r, a, b := ouSetup(t)
	a.unsaved(ouUnsaved)
	r.put("x.go", ouUnsaved) // A saves: the disk is its text, its overlay closed
	a.unsaved("")
	want(t, "A saved, B clicks", b.def(t, "a.go", 3, 13, "Do"), "x.go:4")
}

func TestZZOtherUnsavedBoth(t *testing.T) {
	_, a, b := ouSetup(t)
	a.unsaved(ouUnsaved)
	b.unsaved(ouOther) // B fed last: gopls holds B's text
	want(t, "both unsaved, A clicks (B's text in gopls)", a.def(t, "a.go", 3, 13, "Do"), "x.go:5 stale moved")
	want(t, "both unsaved, B clicks", b.def(t, "a.go", 3, 13, "Do"), "x.go:5 stale")

	a.unsaved("") // A closes (or saves): B's text stays in gopls, B's own
	want(t, "A closed, B's text stays", b.def(t, "a.go", 3, 13, "Do"), "x.go:5 stale")
	want(t, "A closed, A clicks: B's text", a.def(t, "a.go", 3, 13, "Do"), "x.go:5 stale moved")
}

func TestZZOtherUnsavedOtherWorktree(t *testing.T) {
	r, a, _ := ouSetup(t)
	for _, args := range [][]string{{"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "x"}} {
		if out, err := testgit.Command(r.root, args...).CombinedOutput(); err != nil {
			t.Fatal(string(out), err)
		}
	}
	wt := filepath.Join(filepath.Dir(r.root), filepath.Base(r.root)+"-wt")
	if out, err := testgit.Command(r.root, "worktree", "add", "-q", wt).CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	other := newOuEditor(t, r.fr, wt)
	other.unsaved(ouUnsaved) // another worktree's x.go: its own folder
	if v := other.def(t, "a.go", 3, 13, "Do"); marks(v) != "x.go:4 stale" {
		t.Fatalf("the other worktree's own answer: %q", marks(v))
	}
	want(t, "unsaved in another worktree, A clicks", a.def(t, "a.go", 3, 13, "Do"), "x.go:3")
}
