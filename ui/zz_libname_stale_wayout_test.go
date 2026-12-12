package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/index/lookup"
	"github.com/somefunprojects/kaagaz/view"
)

// The way out of a stale library excerpt (KNOWN-LIMITS, "a held lib
// excerpt keeps old text"): close the references list and every tab of
// the file, then run references again: the new list reads the disk.
func TestZZLibNameStaleWayOutCloseListThenRerun(t *testing.T) {
	r := newOutsideRig(t)
	w, s := r.w, r.s
	a := filepath.Join(r.root, "a.go")
	v1 := "package http\n\nfunc Get(url string) {\n\t// V1_MARKER\n\tHelper()\n}\n" +
		strings.Repeat("// filler\n", 25) + "func Get2() {\n\tGet(\"x\")\n}\n"
	if err := os.WriteFile(r.client, []byte(v1), 0o644); err != nil {
		t.Fatal(err)
	}
	r.answer("refs", a, 6, 7, lookup.Loc{Path: r.client, Line: 3, Col: 6}, lookup.Loc{Path: r.client, Line: 33, Col: 2})
	r.at("Get", CmdReferences)
	if w.listResults() == nil {
		t.Fatalf("premise: no list (%q)", w.Message())
	}
	excerpt := func() string {
		mb := w.listResults()
		if mb == nil {
			t.Fatalf("no list (%q)", w.Message())
		}
		snap := mb.m.Snapshot()
		for i := 0; i < snap.Len(); i++ {
			if it := snap.Item(i); it.Kind == view.TextWindow && it.Text != nil && it.Text.Doc != nil {
				return it.Text.Doc.Buf.Snapshot().Text().String()
			}
		}
		t.Fatal("no excerpt")
		return ""
	}
	if !strings.Contains(excerpt(), "V1_MARKER") {
		t.Fatal("premise: V1 not shown")
	}
	if err := os.WriteFile(r.client, []byte(strings.ReplaceAll(v1, "V1_MARKER", "V2_MARKER")), 0o644); err != nil {
		t.Fatal(err)
	}
	w.CheckDisk(r.client)
	s.settle()
	w.CloseMultibuffer(s.h)
	s.settle()
	if w.listResults() != nil || w.tabs[r.client] != nil {
		t.Fatalf("premise: list or tab still open (tab %v)", w.tabs[r.client] != nil)
	}
	if err := w.Open(s.h, "a.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	r.at("Get", CmdReferences)
	if got := excerpt(); !strings.Contains(got, "V2_MARKER") {
		t.Fatalf("after closing the list and re-running: still %q", got[:60])
	}
}
