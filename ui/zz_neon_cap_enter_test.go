package ui

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/ui/mbuf"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

// Entering a search result (mbEnter / double-clicking its head) that is a
// read-only copy past MaxFiles must open the file tab at the line the result
// shows, not at line 1.
func TestZZNeonEnterCopyResultGoesToShownLine(t *testing.T) {
	var target strings.Builder
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&target, "line %d\n", i)
	}
	files := map[string]string{
		"a.go": "package a\nfunc A() {}\n",
		"b.go": "package a\nfunc B() {}\n",
		"z.go": target.String(),
	}
	r := newDefRigOf(t, files)
	r.showHits(refLine("a.go", 2), refLine("b.go", 2), refLine("z.go", 30))
	// Force z.go past the cap as a read-only copy while all 3 short excerpts fit
	// in view (Seen puts a.go and b.go in the top 2, keeping z.go as a Copy).
	r.w.listResults().m.MaxFiles = 2
	r.w.listResults().m.Rebuild()
	r.settle()
	r.frame()

	if _, copies := r.w.listResults().m.Counts(); copies == 0 {
		t.Fatal("setup: expected z.go to remain a Copy")
	}
	snap := r.w.listResults().m.Snapshot()
	var zCode view.ItemID
	for i := range snap.Len() {
		if it := snap.Item(i); it.Text != nil && r.w.listResults().m.PathOf(it.ID) == "z.go" {
			zCode = it.ID
		}
	}
	if zCode == 0 {
		t.Fatal("missing z.go code item")
	}

	if !r.w.mbEnter(r.h, r.w.listResults(), zCode) {
		t.Fatal("mbEnter returned false on z.go copy")
	}
	r.settle()

	if r.w.cur.path != "z.go" {
		t.Fatalf("cur file = %q, want z.go", r.w.cur.path)
	}
	head := r.w.cur.ed.Selections().Main().Head
	gotLine := r.w.cur.doc.Buf.Snapshot().Text().OffsetToPoint(head).Line + 1
	if gotLine != 30 {
		t.Fatalf("entered z.go at line %d, want line 30", gotLine)
	}
}

// A file that failed to read in a multibuffer must stay failed until the person
// reopens — even if scrolling other files pushes the failed file past MaxFiles
// (where MB falls back to Disk.Copy).
func TestZZNeonFailedReadStaysFailedAcrossCap(t *testing.T) {
	files := map[string]string{
		"a.go":   "package a\nfunc A() {}\n",
		"bad.go": "package a\nfunc Bad() {}\n",
		"b.go":   "package a\nfunc B() {}\n",
		"c.go":   "package a\nfunc C() {}\n",
	}
	r := newDefRigOf(t, files)
	badAbs := filepath.Join(r.w.cfg.Root, "bad.go")
	r.g.mu.Lock()
	r.g.fail[badAbs] = errors.New("permission denied")
	r.g.mu.Unlock()

	if err := r.w.OpenMultibuffer(r.h, []string{"bad.go:1-1", "b.go:1-1", "c.go:1-1"}); err != nil {
		t.Fatal(err)
	}
	r.settle()
	reads1, _ := r.g.count(badAbs)
	if reads1 == 0 {
		t.Fatal("setup: bad.go was never read")
	}

	// Push bad.go past MaxFiles by making b.go and c.go the 2 live files.
	r.w.listResults().m.MaxFiles = 2
	bid, _ := r.w.listResults().m.ID("code|b.go:1-1#0")
	cid, _ := r.w.listResults().m.ID("code|c.go:1-1#0")
	r.w.listResults().m.Seen([]view.ItemID{bid, cid})
	r.w.listResults().m.Rebuild()
	r.settle()

	if reads2, _ := r.g.count(badAbs); reads2 != reads1 {
		t.Fatalf("bad.go was re-read without reopening: reads %d -> %d", reads1, reads2)
	}
}

// An open file past MaxFiles that is edited in its file tab (unsaved edits)
// must become live in the multibuffer so the multibuffer draws its current text,
// not the stale read-only copy.
func TestZZNeonModifiedCopyBecomesLive(t *testing.T) {
	files := map[string]string{
		"a.go": "package a\nfunc A() {}\n",
		"z.go": "package a\nfunc OldName() {}\n",
	}
	refs := make([]wire.Ref, 0, mbuf.DefaultMaxFiles+1)
	for i := range mbuf.DefaultMaxFiles {
		name := fmt.Sprintf("f%02d.go", i)
		files[name] = fmt.Sprintf("package a\nfunc F%02d() {}\n", i)
		refs = append(refs, refLine(name, 2))
	}
	refs = append(refs, refLine("z.go", 2))

	r := newDefRigOf(t, files)
	r.showHits(refs...)

	const zKey = "code|z.go:2#0"
	if st, why := r.w.listResults().m.State(zKey); st != mbuf.Copy {
		t.Fatalf("setup: z.go state = %v (%q), want Copy", st, why)
	}
	// Open z.go in its file tab and edit it (unsaved edits).
	r.openTab("z.go")
	z := r.w.tabs["z.go"]
	z.ed.ReplaceText(len("package a\nfunc "), len("package a\nfunc OldName"), "NewName")
	// Pump several frames without scrolling z.go into view: poll + Recount run,
	// yet nothing rebuilds the multibuffer to promote the modified file.
	for range 4 {
		r.frame()
	}

	if st, why := r.w.listResults().m.State(zKey); st != mbuf.Live {
		t.Fatalf("z.go state after unsaved edit in its tab = %v (%q), want Live", st, why)
	}
}
