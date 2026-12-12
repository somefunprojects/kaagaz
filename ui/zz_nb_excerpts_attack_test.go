package ui

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/ui/mbuf"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

// Builder's attacks on the cap, enter and failed reads (nb-excerpts).

// nbShown is the text the multibuffer's item of key shows: its window's
// lines of its document, as they are now ("" for no text item).
func nbShown(r *defRig, key string) string {
	id, ok := r.w.listResults().m.ID(key)
	if !ok {
		return ""
	}
	s := r.w.listResults().m.Snapshot()
	for i := range s.Len() {
		it := s.Item(i)
		if it.ID != id || it.Text == nil || it.Text.Window == nil {
			continue
		}
		snap := it.Text.Doc.Buf.Snapshot()
		w, ok := it.Text.Window(snap)
		if !ok || w.Hide {
			return ""
		}
		text := snap.Text()
		return text.Slice(text.LineStart(w.First), text.LineEnd(w.Last)).String()
	}
	return ""
}

// nbRig is 64 files and z.go, a hit in each: z.go is past the cap.
func nbRig(t *testing.T, z string) (*defRig, string) {
	files := map[string]string{"a.go": "package a\nfunc A() {}\n", "z.go": z}
	refs := make([]wire.Ref, 0, mbuf.DefaultMaxFiles+1)
	for i := range mbuf.DefaultMaxFiles {
		name := fmt.Sprintf("f%02d.go", i)
		files[name] = fmt.Sprintf("package a\nfunc F%02d() {}\n", i)
		refs = append(refs, refLine(name, 2))
	}
	refs = append(refs, refLine("z.go", 2))
	r := newDefRigOf(t, files)
	r.showHits(refs...)
	return r, "code|z.go:2#0"
}

// File 65: opened in a tab, typed in, the typing taken back, typed again
// and saved, the tab closed, opened again; the cap moved (the results shown
// again) while edits are unsaved. At every step the excerpt shows the line
// as the tab has it (or the disk, with no tab).
func TestNBAttackFile65Lifecycle(t *testing.T) {
	r, zKey := nbRig(t, "package a\nfunc OldName() {}\n")
	if st, _ := r.w.listResults().m.State(zKey); st != mbuf.Copy {
		t.Fatalf("setup: z.go is %v, want a copy", st)
	}
	want := func(step, line string) {
		t.Helper()
		r.frame()
		if got := nbShown(r, zKey); got != line {
			st, why := r.w.listResults().m.State(zKey)
			t.Fatalf("%s: z.go's excerpt shows %q, want %q (state %v %q)", step, got, line, st, why)
		}
	}
	r.openTab("z.go")
	z := r.w.tabs["z.go"]
	want("opened in a tab", "func OldName() {}")
	if st, _ := r.w.listResults().m.State(zKey); st != mbuf.Live {
		t.Fatalf("z.go open in a tab, within the files open: %v, want live", st)
	}
	off := len("package a\nfunc ")
	z.ed.ReplaceText(off, off+len("OldName"), "NewName")
	want("typed in its tab", "func NewName() {}")
	z.ed.ReplaceText(off, off+len("NewName"), "OldName")
	want("typing taken back", "func OldName() {}")
	z.ed.ReplaceText(off, off+len("OldName"), "Saved")
	r.save("z.go")
	want("saved", "func Saved() {}")
	if err := r.w.CloseFile(r.h, "z.go"); err != nil {
		t.Fatal(err)
	}
	r.w.listResults().m.Rebuild()
	r.until("z.go's copy read", func() bool { r.frame(); st, _ := r.w.listResults().m.State(zKey); return st != mbuf.Loading })
	want("tab closed, built again", "func Saved() {}")
	r.openTab("z.go")
	z = r.w.tabs["z.go"]
	want("opened again", "func Saved() {}")
	z.ed.ReplaceText(off, off+len("Saved"), "Unsaved")
	want("typed again", "func Unsaved() {}")
	// the cap moves: the results shown again, the other 64 seen first
	refs := make([]wire.Ref, 0, mbuf.DefaultMaxFiles+1)
	for i := range mbuf.DefaultMaxFiles {
		refs = append(refs, refLine(fmt.Sprintf("f%02d.go", i), 2))
	}
	r.showHits(append(refs, refLine("z.go", 2))...)
	want("results shown again with unsaved edits", "func Unsaved() {}")
	if st, _ := r.w.listResults().m.State(zKey); st != mbuf.Live {
		t.Fatalf("z.go with unsaved edits is %v after the results were shown again, want live", st)
	}
}

// File 65 open in a tab with no edits takes in an agent's edit: the
// excerpt shows it.
func TestNBAttackFile65AgentEdit(t *testing.T) {
	r, zKey := nbRig(t, "package a\nfunc OldName() {}\n")
	r.openTab("z.go")
	r.put("z.go", "OldName", "AgentName")
	r.frame()
	if got := nbShown(r, zKey); got != "func AgentName() {}" {
		t.Fatalf("after an agent's edit in z.go's buffer the excerpt shows %q", got)
	}
}

// capRig is a.go (the open tab), b.go and z.go, a hit on z.go line 30;
// with a cap of 2 z.go is a copy.
func capRig(t *testing.T) (*defRig, view.ItemID) {
	var target strings.Builder
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&target, "line %d\n", i)
	}
	r := newDefRigOf(t, map[string]string{"a.go": "package a\nfunc A() {}\n", "b.go": "package a\nfunc B() {}\n", "z.go": target.String()})
	r.showHits(refLine("a.go", 2), refLine("b.go", 2), refLine("z.go", 30))
	r.w.listResults().m.MaxFiles = 2
	r.w.listResults().m.Rebuild()
	r.settle()
	r.frame()
	snap := r.w.listResults().m.Snapshot()
	var z view.ItemID
	for i := range snap.Len() {
		if it := snap.Item(i); it.Text != nil && r.w.listResults().m.PathOf(it.ID) == "z.go" {
			z = it.ID
		}
	}
	if st, _ := r.w.listResults().m.State("code|z.go:30#0"); st != mbuf.Copy || z == 0 {
		t.Fatalf("setup: z.go is %v, want a copy", st)
	}
	return r, z
}

func nbCurLine(r *defRig) (string, string) {
	text := r.w.cur.doc.Buf.Snapshot().Text()
	ln := text.OffsetToPoint(r.w.cur.ed.Selections().Main().Head).Line
	return r.w.cur.path, text.Slice(text.LineStart(ln), text.LineEnd(ln)).String()
}

// Entering a copy's result after the file's lines moved on disk (three
// lines put above the hit since the copy was read): the tab opens at the
// line the result showed, by its text, by a press on its head and by the
// key.
func TestNBAttackEnterCopyAfterLinesMoved(t *testing.T) {
	for _, how := range []string{"head", "key"} {
		t.Run(how, func(t *testing.T) {
			r, z := capRig(t)
			text := r.w.listResults().m.Snapshot()
			_ = text
			var moved strings.Builder
			moved.WriteString("new 1\nnew 2\nnew 3\n")
			for i := 1; i <= 40; i++ {
				fmt.Fprintf(&moved, "line %d\n", i)
			}
			r.diskWrite("z.go", moved.String())
			switch how {
			case "head":
				var head view.ItemID
				for _, e := range []string{"head|z.go:30#0", "file|z.go"} {
					if id, ok := r.w.listResults().m.ID(e); ok {
						head = id
					}
				}
				if head == 0 { // the head is whatever heads z's code item
					head = z
				}
				if !r.w.mbEnter(r.h, r.w.listResults(), head) {
					t.Fatal("mbEnter refused z.go's head")
				}
			case "key":
				r.w.setFocus(r.h, paneRight)
				r.w.listResults().list.FocusItem(paneHost{r.h}, z)
				if !r.w.mbEnter(r.h, r.w.listResults(), 0) {
					t.Fatal("mbEnter (the key) refused the caret's result")
				}
			}
			r.settle()
			r.until("z.go open", func() bool { r.frame(); return r.w.cur.path == "z.go" })
			if p, line := nbCurLine(r); p != "z.go" || line != "line 30" {
				t.Fatalf("entered %s at %q, want z.go at \"line 30\"", p, line)
			}
		})
	}
}

// A failed read: the promotion fails, the file then becomes readable and
// the cap moves; it stays failed, says how to retry, and is not read
// again; opening the view again reads it.
func TestNBAttackFailedReadThenReadable(t *testing.T) {
	r := newDefRigOf(t, map[string]string{
		"a.go": "package a\nfunc A() {}\n", "bad.go": "package a\nfunc Bad() {}\n",
		"b.go": "package a\nfunc B() {}\n", "c.go": "package a\nfunc C() {}\n",
	})
	badAbs := filepath.Join(r.w.cfg.Root, "bad.go")
	// bad.go first a copy past a cap of one, then promoted: its read fails
	if err := r.w.OpenMultibuffer(r.h, []string{"b.go:1-1", "bad.go:1-1", "c.go:1-1"}); err != nil {
		t.Fatal(err)
	}
	r.settle()
	r.w.listResults().m.MaxFiles = 1
	r.w.listResults().m.Rebuild()
	r.settle()
	r.g.mu.Lock()
	r.g.fail[badAbs] = errors.New("permission denied")
	r.g.mu.Unlock()
	if st, _ := r.w.listResults().m.State("code|bad.go:1-1#0"); st != mbuf.Copy {
		t.Fatalf("setup: bad.go is %v, want a copy past a cap of one", st)
	}
	r.w.listResults().m.MaxFiles = 2 // the cap moves: bad.go (seen, second) is made live, and its read fails
	r.w.listResults().m.Rebuild()
	// the read is a goroutine: wait for it by condition, not by a count of frames (50 frames
	// took 30 ms and lost to a loaded machine in 6 land tries, 2026-12-04..05)
	r.until("bad.go's failed read after its promotion", func() bool {
		st, why := r.w.listResults().m.State("code|bad.go:1-1#0")
		return st == mbuf.Failed || !strings.Contains(why, "loading") // settled some other way: the check below says how
	})
	if st, why := r.w.listResults().m.State("code|bad.go:1-1#0"); st != mbuf.Failed {
		n, _ := r.g.count(badAbs)
		t.Fatalf("bad.go after its promotion failed: %v %q (reads %d, files %v)", st, why, n, r.w.listResults().m.Files())
	}
	st, why := r.w.listResults().m.State("code|bad.go:1-1#0")
	if !strings.Contains(why, "permission denied") || !strings.Contains(why, "to retry") {
		t.Fatalf("bad.go failed with %q, want the reason and how to retry", why)
	}
	if got := nbShown(r, "code|bad.go:1-1#0"); got != "" {
		t.Fatalf("failed bad.go still shows text %q", got)
	}
	reads, _ := r.g.count(badAbs)
	// readable now; the cap moves both ways
	r.g.mu.Lock()
	delete(r.g.fail, badAbs)
	r.g.mu.Unlock()
	for _, max := range []int{1, 3, 2} {
		r.w.listResults().m.MaxFiles = max
		b, _ := r.w.listResults().m.ID("code|b.go:1-1#0")
		c, _ := r.w.listResults().m.ID("code|c.go:1-1#0")
		r.w.listResults().m.Seen([]view.ItemID{b, c})
		r.w.listResults().m.Rebuild()
		r.settle()
		r.frame()
		if st, _ = r.w.listResults().m.State("code|bad.go:1-1#0"); st != mbuf.Failed {
			t.Fatalf("cap %d: bad.go is %v before a reopen, want failed (R59a)", max, st)
		}
	}
	if n, _ := r.g.count(badAbs); n != reads {
		t.Fatalf("bad.go read again without a reopen: %d -> %d", reads, n)
	}
	// reopening the view is the retry
	if err := r.w.OpenMultibuffer(r.h, []string{"b.go:1-1", "bad.go:1-1", "c.go:1-1"}); err != nil {
		t.Fatal(err)
	}
	r.until("bad.go read again", func() bool {
		r.frame()
		st, _ := r.w.listResults().m.State("code|bad.go:1-1#0")
		return st == mbuf.Live || st == mbuf.Copy
	})
	if got := nbShown(r, "code|bad.go:1-1#0"); got != "package a" {
		t.Fatalf("bad.go after the reopen shows %q", got)
	}
}

// cmd-K's seen check on an excerpt line another writer changed in the
// file's buffer (the tab's): refused
// before a frame paints the change, and the excerpt's editor sees it as it
// is after one.
func TestNBAttackSeenAfterTabEdit(t *testing.T) {
	r := newDefRigOf(t, map[string]string{"a.go": "package a\nfunc A() {}\n", "b.go": "package a\nfunc B() {}\n"})
	r.showHits(refLine("a.go", 2), refLine("b.go", 2))
	r.frame()
	key := "code|b.go:2#0"
	id, _ := r.w.listResults().m.ID(key)
	ed := r.w.listResults().list.EditorOf(id)
	text := ed.Doc.Buf.Snapshot().Text()
	from, to := text.LineStart(1), text.LineEnd(1)
	if !ed.SeenAsIs(from, to, false) {
		t.Fatal("setup: b.go's line 2 not seen as painted")
	}
	r.openTab("b.go")
	// another writer's edit through the tab's buffer (the person's own count
	// as seen, R84 per view): no frame between it and the check
	bd := r.w.tabs["b.go"].doc
	snap := bd.Buf.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: from + len("func "), End: from + len("func B"), Text: "Bee"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bd.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}
	ed.Selections() // the editor at the buffer's head, as a key's settle brings it
	text = ed.Doc.Buf.Snapshot().Text()
	from, to = text.LineStart(1), text.LineEnd(1)
	if ed.SeenAsIs(from, to, false) {
		t.Fatal("the excerpt's line changed in the tab counts as seen before any frame painted it")
	}
	r.frame()
	r.frame()
	if got := nbShown(r, key); got != "func Bee() {}" {
		t.Fatalf("excerpt shows %q", got)
	}
	if !ed.SeenAsIs(from, to, false) {
		t.Fatal("the changed line not seen after frames painted it")
	}
}

// Round 2: a copy past the cap of a file whose tab is behind the disk
// (no unsaved edits, the disk changed, no reload yet): it shows the tab's
// text and is never read from disk while the tab has the file; the tab's
// reload arriving late makes it once again; unsaved edits make it live;
// the tab closed, it is read from disk once.
func TestNBAttack2DiskAheadOfTab(t *testing.T) {
	var z strings.Builder
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&z, "line %d\n", i)
	}
	r := newDefRigOf(t, map[string]string{"a.go": "package a\nfunc A() {}\n", "b.go": "package a\nfunc B() {}\n", "z.go": z.String()})
	r.openTab("b.go")
	r.openTab("z.go")
	r.showHits(refLine("a.go", 2), refLine("b.go", 2), refLine("z.go", 30))
	r.w.listResults().m.MaxFiles = 2
	r.w.listResults().m.Rebuild()
	r.settle()
	r.frame()
	key := "code|z.go:30#0"
	zAbs := filepath.Join(r.w.cfg.Root, "z.go")
	if st, _ := r.w.listResults().m.State(key); st != mbuf.Copy {
		t.Fatalf("setup: z.go is %v, want a copy", st)
	}
	reads, _ := r.g.count(zAbs)
	quiet := func(step string) {
		t.Helper()
		was, _ := r.g.count(zAbs)
		for range 20 {
			r.frame()
			r.settle()
		}
		if n, _ := r.g.count(zAbs); n != was {
			t.Fatalf("%s: z.go read %d times in 20 quiet frames", step, n-was)
		}
		tab := r.w.tabs["z.go"]
		if tab == nil {
			return
		}
		text := tab.doc.Buf.Snapshot().Text()
		want := text.Slice(text.LineStart(29), text.LineEnd(29)).String() // a copy: the tab's line 30
		if st, _ := r.w.listResults().m.State(key); st == mbuf.Live {
			want = "line 30" // live: the hit's line, wherever it moved
		}
		if got := nbShown(r, key); got != want {
			st, why := r.w.listResults().m.State(key)
			t.Fatalf("%s: excerpt shows %q, the tab's line 30 is %q (%v %q)", step, got, want, st, why)
		}
	}
	r.diskWrite("z.go", "new 1\n"+z.String())
	for _, max := range []int{3, 2} { // the cap moves and back
		r.w.listResults().m.MaxFiles = max
		r.w.listResults().m.Rebuild()
		r.settle()
	}
	quiet("disk ahead of the tab")
	if n, _ := r.g.count(zAbs); n != reads {
		t.Fatalf("z.go read %d times while its tab had it", n-reads)
	}
	// the reload arrives late
	d := r.w.tabs["z.go"].doc
	d.CheckDisk()
	r.until("the tab's reload", func() bool {
		r.frame()
		return strings.HasPrefix(d.Buf.Snapshot().Text().String(), "new 1") && !d.Busy()
	})
	quiet("after the late reload")
	// unsaved edits: live
	r.w.tabs["z.go"].ed.ReplaceText(0, 0, "x")
	r.frame()
	if st, _ := r.w.listResults().m.State(key); st != mbuf.Live {
		t.Fatalf("with unsaved edits z.go is %v, want live", st)
	}
	quiet("unsaved edits")
	r.w.tabs["z.go"].ed.ReplaceText(0, 1, "")
	r.save("z.go")
	quiet("saved")
	// the tab closed: the disk's text, read once
	if err := r.w.CloseFile(r.h, "z.go"); err != nil {
		t.Fatal(err)
	}
	was, _ := r.g.count(zAbs)
	r.w.listResults().m.Rebuild()
	r.until("z.go's copy", func() bool {
		r.frame()
		st, _ := r.w.listResults().m.State(key)
		return st == mbuf.Copy || st == mbuf.Live
	})
	quiet("tab closed")
	if n, _ := r.g.count(zAbs); n-was > 1 {
		t.Fatalf("tab closed: z.go read %d times", n-was)
	}
}

// A copy past the cap of a CRLF file with non-ASCII lines and a long line,
// at a narrow width: entering it lands on the line it shows.
func TestNBAttack2CRLFNonASCIINarrowEnter(t *testing.T) {
	var z strings.Builder
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&z, "ligne %d é✓ %s\r\n", i, strings.Repeat("long ", 3*(i%3)))
	}
	r := newDefRigOf(t, map[string]string{"a.go": "package a\nfunc A() {}\n", "b.go": "package a\nfunc B() {}\n", "z.go": z.String()})
	r.size = port.Point{X: 420, Y: 900}
	r.showHits(refLine("a.go", 2), refLine("b.go", 2), refLine("z.go", 30))
	r.w.listResults().m.MaxFiles = 2
	r.w.listResults().m.Rebuild()
	r.settle()
	r.frame()
	key := "code|z.go:30#0"
	if st, _ := r.w.listResults().m.State(key); st != mbuf.Copy {
		t.Fatalf("setup: z.go is %v, want a copy", st)
	}
	shown := nbShown(r, key)
	if !strings.HasPrefix(shown, "ligne 30 é✓") {
		t.Fatalf("copy shows %q", shown)
	}
	id, _ := r.w.listResults().m.ID(key)
	if !r.w.mbEnter(r.h, r.w.listResults(), id) {
		t.Fatal("mbEnter refused")
	}
	r.settle()
	r.until("z.go open", func() bool { r.frame(); return r.w.cur.path == "z.go" })
	if _, line := nbCurLine(r); !strings.HasPrefix(line, "ligne 30 é✓") {
		t.Fatalf("entered at %q", line)
	}
}

// File 65 made live by typing in its tab; then undo in the results view
// (the caret in its excerpt): the typing is undone, in at most two presses
// (R60: a change not in view is shown first).
func TestNBAttack2UndoInViewAfterCopyWentLive(t *testing.T) {
	r, zKey := nbRig(t, "package a\nfunc OldName() {}\n")
	r.openTab("z.go")
	z := r.w.tabs["z.go"]
	off := len("package a\nfunc ")
	z.ed.ReplaceText(off, off+len("OldName"), "NewName")
	r.frame()
	if st, _ := r.w.listResults().m.State(zKey); st != mbuf.Live {
		t.Fatalf("z.go typed in is %v, want live", st)
	}
	id, _ := r.w.listResults().m.ID(zKey)
	r.w.listResults().list.ScrollToItem(id)
	r.frame()
	r.w.setFocus(r.h, paneRight)
	r.w.listResults().list.FocusItem(paneHost{r.h}, id)
	r.frame()
	for i := 0; i < 2 && strings.Contains(z.doc.Buf.Snapshot().Text().String(), "NewName"); i++ {
		r.key("cmd-z")
		r.frame()
	}
	if text := z.doc.Buf.Snapshot().Text().String(); !strings.Contains(text, "OldName") {
		t.Fatalf("after undo in the view z.go is %q", text)
	}
	if got := nbShown(r, zKey); got != "func OldName() {}" {
		t.Fatalf("excerpt shows %q", got)
	}
}
