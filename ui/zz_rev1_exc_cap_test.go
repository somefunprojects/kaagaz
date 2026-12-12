package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/ui/mbuf"
	"github.com/somefunprojects/kaagaz/view"
)

// Reviewer rev1 of nb-excerpts: the cap, Promote, enter.

// rev1Lines is n lines "line 1".."line n".
func rev1Lines(n int, pre string) string {
	var b strings.Builder
	b.WriteString(pre)
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	return b.String()
}

// Three files open in tabs, a cap of two: z.go is a copy past the cap. Its
// file changes on disk while its tab (no unsaved edits) has not taken the
// change in yet (no watcher has fired), and the results are shown again (a
// new copy is read). The excerpt settles: it shows one text, and the file
// is not read again and again, frame after frame.
func TestZZRev1ExcCapCopyDiskAheadOfTabSettles(t *testing.T) {
	r := newDefRigOf(t, map[string]string{"a.go": "package a\nfunc A() {}\n", "b.go": "package a\nfunc B() {}\n", "z.go": rev1Lines(40, "")})
	r.openTab("b.go")
	r.openTab("z.go")
	r.showHits(refLine("a.go", 2), refLine("b.go", 2), refLine("z.go", 30))
	r.w.listResults().m.MaxFiles = 2
	r.w.listResults().m.Rebuild()
	r.settle()
	r.frame()
	key := "code|z.go:30#0"
	if st, _ := r.w.listResults().m.State(key); st != mbuf.Copy {
		t.Fatalf("setup: z.go is %v, want a copy (three open, cap two)", st)
	}
	r.diskWrite("z.go", rev1Lines(40, "new 1\n"))
	r.w.listResults().m.MaxFiles = 3 // the cap moves and back: live (the copy let go), then a copy read again
	r.w.listResults().m.Rebuild()
	r.settle()
	r.w.listResults().m.MaxFiles = 2
	r.w.listResults().m.Rebuild()
	r.settle()
	zAbs := filepath.Join(r.w.cfg.Root, "z.go")
	before, _ := r.g.count(zAbs)
	for range 40 {
		r.frame()
		r.settle()
	}
	after, _ := r.g.count(zAbs)
	if after-before > 2 {
		st, why := r.w.listResults().m.State(key)
		t.Fatalf("z.go read %d more times in 40 frames with nothing changing (state %v %q): Promote re-reads it every frame", after-before, st, why)
	}
	tab := r.w.tabs["z.go"].doc.Buf.Snapshot().Text().String()
	st, why := r.w.listResults().m.State(key)
	t.Logf("state %v %q shows %q; tab has new lines: %v; reads %d", st, why, nbShown(r, key), strings.HasPrefix(tab, "new"), after-before)
}

// Enter on a copy whose file changed on disk before the copy was read
// (three lines put above the hit after the search, then the cap made it a
// copy): the tab opens at the line the excerpt shows.
func TestZZRev1ExcEnterCopyReadAfterDiskMoved(t *testing.T) {
	r := newDefRigOf(t, map[string]string{"a.go": "package a\nfunc A() {}\n", "b.go": "package a\nfunc B() {}\n", "z.go": rev1Lines(40, "")})
	r.showHits(refLine("a.go", 2), refLine("b.go", 2), refLine("z.go", 30))
	r.diskWrite("z.go", rev1Lines(40, "new 1\nnew 2\nnew 3\n"))
	r.w.listResults().m.MaxFiles = 2
	r.w.listResults().m.Rebuild()
	r.settle()
	r.frame()
	key := "code|z.go:30#0"
	if st, _ := r.w.listResults().m.State(key); st != mbuf.Copy {
		t.Skipf("setup: z.go is %v, not a copy", st)
	}
	shown := nbShown(r, key)
	id, _ := r.w.listResults().m.ID(key)
	if !r.w.mbEnter(r.h, r.w.listResults(), id) {
		t.Fatal("mbEnter refused z.go")
	}
	r.settle()
	r.until("z.go open", func() bool { r.frame(); return r.w.cur.path == "z.go" })
	_, line := nbCurLine(r)
	if !strings.HasPrefix(shown, line+"\n") && shown != line {
		t.Fatalf("the excerpt shows %q; enter landed on %q", shown, line)
	}
}

// 65 files all open in tabs, a hit in each: the 65th is a copy. Typed in
// its tab, it shows the typing; the typing undone (no unsaved edits, the
// tab's text the disk's), it shows the line as the tab has it, and the
// view settles.
func TestZZRev1ExcAllOpenFile65TypeUndo(t *testing.T) {
	r, zKey := nbRig(t, "package a\nfunc OldName() {}\n")
	for i := range mbuf.DefaultMaxFiles {
		r.openTab(fmt.Sprintf("f%02d.go", i))
	}
	r.openTab("a.go")
	r.openTab("z.go")
	r.frame()
	r.frame()
	z := r.w.tabs["z.go"]
	off := len("package a\nfunc ")
	z.ed.ReplaceText(off, off+len("OldName"), "NewName")
	r.frame()
	r.frame()
	if got := nbShown(r, zKey); got != "func NewName() {}" {
		st, why := r.w.listResults().m.State(zKey)
		t.Fatalf("typed in z.go's tab: excerpt shows %q (%v %q)", got, st, why)
	}
	z.ed.ReplaceText(off, off+len("NewName"), "OldName")
	for range 6 {
		r.frame()
		r.settle()
	}
	if got := nbShown(r, zKey); got != "func OldName() {}" {
		st, why := r.w.listResults().m.State(zKey)
		t.Fatalf("typing taken back: excerpt shows %q (%v %q)", got, st, why)
	}
	zAbs := filepath.Join(r.w.cfg.Root, "z.go")
	before, _ := r.g.count(zAbs)
	for range 20 {
		r.frame()
	}
	if after, _ := r.g.count(zAbs); after-before > 1 {
		t.Fatalf("z.go read %d times in 20 quiet frames", after-before)
	}
	_ = view.ItemID(0)
}

// A live result, lines typed above it in its tab, the caret in another
// result: entering it (its id, as a press on its head does) lands on the
// line it shows.
func TestZZRev1ExcEnterLiveAfterLinesAbove(t *testing.T) {
	r := newDefRigOf(t, map[string]string{"a.go": "package a\nfunc A() {}\n", "z.go": rev1Lines(40, "")})
	r.showHits(refLine("a.go", 2), refLine("z.go", 30))
	r.openTab("z.go")
	r.put("z.go", "line 1\n", "x\ny\nz\nline 1\n")
	key := "code|z.go:30#0"
	shown := nbShown(r, key)
	aid, _ := r.w.listResults().m.ID("code|a.go:2#0")
	r.w.setFocus(r.h, paneRight)
	r.w.listResults().list.FocusItem(paneHost{r.h}, aid)
	id, _ := r.w.listResults().m.ID(key)
	if !r.w.mbEnter(r.h, r.w.listResults(), id) {
		t.Fatal("mbEnter refused z.go")
	}
	r.settle()
	r.until("z.go open", func() bool { r.frame(); return r.w.cur.path == "z.go" })
	if _, line := nbCurLine(r); line != "line 30" || !strings.Contains(shown, "line 30") {
		t.Fatalf("excerpt shows %q; enter landed on %q", shown, line)
	}
}
