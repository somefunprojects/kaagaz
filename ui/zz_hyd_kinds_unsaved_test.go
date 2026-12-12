package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/wire"
)

// When an open Go file has unsaved edits (e.g. a commented-out call uncommented
// in the buffer), gopls refs report the buffer's line/col and the multibuffer
// displays the buffer's text, yet classHits reads disk and puts real code
// under Comments and Strings.
func TestZZHydKindsUnsavedGoBuffer(t *testing.T) {
	r := newDefRigOf(t, map[string]string{
		"a.go": "package a\n\n// placeholder comment longer than the call\n",
		"b.go": "package a\n\nfunc Foo() {}\n",
	})
	if err := r.w.Open(r.h, "a.go", nil); err != nil {
		t.Fatal(err)
	}
	r.until("a.go", func() bool { r.frame(); return r.w.cur != nil && r.w.cur.path == "a.go" })
	r.w.cur.ed.ReplaceText(0, r.w.cur.ed.Len(), "package a\n\nfunc Call() { Foo() }\n")
	r.frame()

	// Simulated gopls refs against the unsaved buffer: Foo at a.go:3 col 15, b.go:3 col 6.
	r.showHitsAt([]wire.Ref{refLine("a.go", 3), refLine("b.go", 3)}, [][]int{{15}, {6}}, 0)
	hs := strings.Join(mbHeads(r), "\n")
	if strings.Contains(hs, "Comments and Strings") || !strings.Contains(hs, "lane: Code · 2 files, 2 hits") {
		t.Fatalf("live code in unsaved buffer put in Comments and Strings:\n%s", hs)
	}
}
