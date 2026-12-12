package ui

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/ui/mbuf"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

// An outside library file already open in a file tab: a references list of
// it settles on that tab's document, and a later rebuild of the list names
// it at once again: no "loading…", no naming, w.checks back to 0.
func TestZZLibNameOpenTabThenRebuild(t *testing.T) {
	libBody, line1, line2 := makeTwoHitGoFile("http")
	_, w, s := newLibNameLoopWorkspace(t, map[string]string{"a.go": defSrc})

	extDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	libPath := filepath.Join(extDir, "client.go")
	if err := os.WriteFile(libPath, []byte(libBody), 0o644); err != nil {
		t.Fatal(err)
	}
	const where = "net/http · go1.99.0"
	if !w.addLib(libPath, where) {
		t.Fatal("premise: addLib refused")
	}
	if err := w.Open(s.h, libPath, nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if w.tabs[libPath] == nil || w.cur.path != libPath {
		t.Fatalf("premise: lib file not open in a tab (cur %q, msg %q)", w.cur.path, w.Message())
	}
	if err := w.Open(s.h, "a.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if w.cur.path != "a.go" {
		t.Fatalf("premise: back at %q", w.cur.path)
	}

	libHash := sha256.Sum256([]byte(libBody))
	hits := []wire.LookupHit{
		{Path: libPath, Line: line1, Col: 2, External: true, Lib: where, Disk: libHash},
		{Path: libPath, Line: line2, Col: 2, External: true, Lib: where, Disk: libHash},
	}
	assertRefsTwoExcerptsSettle(t, w, s, libPath, libPath, line1, line2, hits)

	mb := w.listResults()
	if mb == nil {
		t.Fatal("no references list")
	}
	if w.tabs[libPath] == nil {
		t.Fatal("the lib file's tab closed under the list")
	}
	for round := 0; round < 3; round++ {
		mb.bufs.rebuild()
		for i := 0; i < 10; i++ {
			s.frame()
			if mb.bufs.naming[libPath] {
				t.Fatalf("round %d frame %d: naming the lib file again", round, i)
			}
		}
		s.settle()
		w.mu.Lock()
		checks := w.checks
		w.mu.Unlock()
		states := mb.m.States()
		if checks != 0 || len(states) != 2 || states[0] != mbuf.Live || states[1] != mbuf.Live {
			t.Fatalf("round %d after rebuild: checks=%d states=%v files=%v", round, checks, states, mb.m.Files())
		}
		if s.shows(libPath + ": loading…") {
			t.Fatalf("round %d: still shows loading", round)
		}
	}
}

// A gitignored toolchain inside the root is both a workspace file and a
// library one (lookup's finish marks it External+Lib). Already open as an
// editable tab with unsaved edits, a references list of it by its absolute
// path names it by its workspace name: one tab, the edited one, no
// read-only copy beside it (Neon's review round 1, BIG 1).
func TestZZLibNameInsideRootOpenTabNoSplit(t *testing.T) {
	libBody, line1, line2 := makeTwoHitGoFile("fmt")
	rel := ".toolchains/go/src/fmt/print.go"
	root, w, s := newLibNameLoopWorkspace(t, map[string]string{
		"a.go":       defSrc,
		".gitignore": ".toolchains/\n",
		rel:          libBody,
	})
	abs := filepath.Join(root, filepath.FromSlash(rel))
	if err := w.Open(s.h, rel, nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	if w.tabs[rel] == nil || w.cur.path != rel {
		t.Fatalf("premise: %q not open (cur %q)", rel, w.cur.path)
	}
	doc := w.tabs[rel].doc
	w.cur.ed.Exec(paneHost{s.h}, "edit.insert", view.Args{Text: "// UNSAVED_EDIT\n"})
	s.frame()
	if !doc.Modified() {
		t.Fatal("premise: edit did not mark the tab modified")
	}
	if err := w.Open(s.h, "a.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	sum := sha256.Sum256([]byte(libBody))
	w.SetDef(func(context.Context, DefRequest) (wire.LookupResult, error) {
		return wire.LookupResult{Layer: wire.LayerGopls, Groups: []wire.HitGroup{{Count: 2, Hits: []wire.LookupHit{
			{Path: abs, Line: line1, Col: 2, External: true, Lib: "fmt · go1.99.0", Disk: sum},
			{Path: abs, Line: line2, Col: 2, External: true, Lib: "fmt · go1.99.0", Disk: sum},
		}}}}, nil
	})
	text := w.cur.doc.Buf.Snapshot().Text().String()
	at := strings.Index(text, "Helper")
	w.cur.ed.SelectRange(s.h, at+1, at+1)
	s.frame()
	if !w.Run(s.h, CmdReferences) {
		t.Fatal("CmdReferences did not run")
	}
	s.settle()
	for i := 0; i < 20; i++ {
		s.frame()
	}
	s.settle()
	mb := w.listResults()
	if mb == nil {
		t.Fatalf("no references list (msg %q)", w.Message())
	}
	if w.tabs[abs] != nil {
		t.Fatalf("split: a second tab %q (ro %q) beside the edited %q", abs, w.tabs[abs].doc.ReadOnlyReason(), rel)
	}
	if w.tabs[rel] == nil || w.tabs[rel].doc != doc || !doc.Modified() {
		t.Fatalf("the edited tab %q is gone or replaced", rel)
	}
	if files := mb.m.Files(); len(files) != 1 || files[0] != rel {
		t.Fatalf("list files %v, want [%q]", files, rel)
	}
	w.mu.Lock()
	checks := w.checks
	w.mu.Unlock()
	if checks != 0 || w.Busy() {
		t.Fatalf("not idle: checks=%d busy=%v", checks, w.Busy())
	}
}
