package ui

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// Tick from bytes: the review grants a tick only from bytes it has seen as
// they will be saved (the file's format, not the buffer's open-time one),
// and never for a copy item whose tab is unsure.

type tbRig struct {
	w    *Workspace
	s    *surface
	it   *reviewdoc.Item
	tb   *tab
	path string
}

// tbPastCap loads 66 changed files (past the copy cap), each written as
// body(i) gives, and opens a clean tab on one unfolded past-cap item's file.
func tbPastCap(t *testing.T, body func(i int) []byte) *tbRig {
	t.Helper()
	dir := t.TempDir()
	root := filepath.Join(dir, "ws")
	files := map[string]string{"open.txt": "open\n"}
	for i := range 66 {
		files[fmt.Sprintf("m%02d.go", i)] = fmt.Sprintf("package p\n\nfunc M%02d() int { return 1 }\n", i)
	}
	if _, err := NewScratchWorkspace(root, files); err != nil {
		t.Fatal(err)
	}
	for i := range 66 {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("m%02d.go", i)), body(i), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	l, err := OpenLoop(LoopOptions{Root: root, Base: "HEAD", StateDir: filepath.Join(dir, "state"), Open: "open.txt", Font: testFont(), ManualAgent: true, Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	w := l.W
	s := newSurface(t, w)
	s.size = port.Point{X: 1100, Y: 500}
	s.settle()
	s.until("review loaded", func() bool {
		return w.CodeView() && !w.Busy() && !w.codeBuilding() && w.rv.shown != nil && len(w.ReviewItems()) >= 66
	})
	for range 3 {
		s.frame()
	}
	snap := w.rv.code.src.Current()
	var it *reviewdoc.Item
	for _, x := range w.rv.shown.Items {
		if snap.IsPastCap(x.Content) && snap.NeedsTabGuard(x.Content) {
			it = x
			break
		}
	}
	if it == nil {
		t.Fatal("premise: no unfolded past-cap item")
	}
	p := filepath.Join(w.cfg.Root, filepath.FromSlash(it.NewPath))
	if err := w.Open(s.h, p, nil); err != nil {
		t.Fatal(err)
	}
	s.until("past-cap tab open and clean", func() bool {
		tb := w.tabs[it.NewPath]
		return tb != nil && tb.doc != nil && tb.doc.OnDisk() && !tb.doc.Modified()
	})
	s.frame()
	return &tbRig{w: w, s: s, it: it, tb: w.tabs[it.NewPath], path: p}
}

// merge writes b to disk and waits until the clean tab has merged it, sure.
func (r *tbRig) merge(t *testing.T, b []byte) {
	t.Helper()
	if err := os.WriteFile(r.path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	want := sha256.Sum256(b)
	for end := time.Now().Add(20 * time.Second); ; {
		h, _, ok := r.tb.doc.SeenAs()
		text, _, mod, f, sure := r.tb.doc.StampSure()
		var enc bytes.Buffer
		if ok && h == want && !mod && sure && view.EncodeAs(&enc, text, f) == nil && sha256.Sum256(enc.Bytes()) == want {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("premise: tab never merged the write (ok=%v mod=%v sure=%v)", ok, mod, sure)
		}
		r.tb.doc.CheckDisk()
		r.tb.doc.MergeDisk(view.Agent)
		time.Sleep(5 * time.Millisecond)
	}
}

// changed asks both the cache (as it stands) and a fresh computation.
func (r *tbRig) changed(t *testing.T, want bool, what string) {
	t.Helper()
	if got := r.w.changedFolded()[r.it.Content]; got != want {
		t.Errorf("%s: cached changedFolded says %v, want %v", what, got, want)
	}
	r.w.rv.code.changed.snap = nil
	if got := r.w.changedFolded()[r.it.Content]; got != want {
		t.Errorf("%s: fresh changedFolded says %v, want %v", what, got, want)
	}
}

func (r *tbRig) ticked() bool {
	cur, ok := r.w.rv.shown.Item(r.it.Content)
	return ok && cur.State == reviewdoc.Reviewed
}

func tbBody(i int) string { return fmt.Sprintf("package p\n\nfunc M%02d() int { return 2 }\n", i) }

var tbBOM = []byte{0xEF, 0xBB, 0xBF}

// A file the load read with a BOM, its tab clean: the bytes a save writes
// are the load's, so it is not refused (format-aware hashing must not turn
// every BOM file into a false "changed").
func TestTickBytesBOMFileUnchangedTicks(t *testing.T) {
	r := tbPastCap(t, func(i int) []byte { return append(append([]byte{}, tbBOM...), tbBody(i)...) })
	if _, _, _, f, _ := r.tb.doc.StampSure(); !f.BOM {
		t.Fatal("premise: the tab's file format has no BOM")
	}
	r.changed(t, false, "clean BOM file")
	r.w.markItem(r.it)
	if !r.ticked() {
		t.Errorf("clean BOM past-cap %s refused a tick (%q)", r.it.NewPath, r.w.Message())
	}
}

// The BOM removed on disk (text identical) and merged: refused.
func TestTickBytesBOMRemovedRefuses(t *testing.T) {
	r := tbPastCap(t, func(i int) []byte { return append(append([]byte{}, tbBOM...), tbBody(i)...) })
	r.changed(t, false, "clean BOM file")
	text := r.tb.doc.Buf.Snapshot().Text().String()
	r.merge(t, []byte(text))
	r.changed(t, true, "BOM removed")
	r.w.markItem(r.it)
	if r.ticked() {
		t.Errorf("FALSE TICK: %s ticked after its BOM was removed on disk", r.it.NewPath)
	}
}

// LF to CRLF on disk, merged: refused.
func TestTickBytesCRLFFlipRefuses(t *testing.T) {
	r := tbPastCap(t, func(i int) []byte { return []byte(tbBody(i)) })
	r.changed(t, false, "clean LF file")
	text := r.tb.doc.Buf.Snapshot().Text().String()
	r.merge(t, bytes.ReplaceAll([]byte(text), []byte("\n"), []byte("\r\n")))
	r.changed(t, true, "LF to CRLF")
	r.w.markItem(r.it)
	if r.ticked() {
		t.Errorf("FALSE TICK: %s ticked after LF became CRLF on disk", r.it.NewPath)
	}
}

// A BOM added then removed again: the cache misses on each format change
// (the text's revision may not move), and a return to the load's bytes
// is unchanged again, so a tick is not lost when nothing changed.
func TestTickBytesCacheFollowsFormatBothWays(t *testing.T) {
	r := tbPastCap(t, func(i int) []byte { return []byte(tbBody(i)) })
	r.changed(t, false, "clean")
	text := r.tb.doc.Buf.Snapshot().Text().String()
	r.merge(t, append(append([]byte{}, tbBOM...), text...))
	if got := r.w.changedFolded()[r.it.Content]; !got {
		t.Errorf("cache hit across a BOM add says unchanged")
	}
	r.merge(t, []byte(text))
	if got := r.w.changedFolded()[r.it.Content]; got {
		t.Errorf("cache after the BOM went again says changed")
	}
	r.changed(t, false, "back at the load's bytes")
	r.w.markItem(r.it)
	if !r.ticked() {
		t.Errorf("%s back at the load's bytes refused a tick (%q)", r.it.NewPath, r.w.Message())
	}
}

// A ticked past-cap item whose BOM is then added: the tick does not count
// as standing (changedFolded names it); when the BOM goes, it stands again.
func TestTickBytesTickedItemFormatChange(t *testing.T) {
	r := tbPastCap(t, func(i int) []byte { return []byte(tbBody(i)) })
	r.w.markItem(r.it)
	if !r.ticked() {
		t.Fatalf("premise: clean past-cap item did not tick (%q)", r.w.Message())
	}
	r.s.frame()
	r.changed(t, false, "ticked, nothing changed")
	text := r.tb.doc.Buf.Snapshot().Text().String()
	r.merge(t, append(append([]byte{}, tbBOM...), text...))
	r.changed(t, true, "ticked, BOM added")
	r.merge(t, []byte(text))
	r.changed(t, false, "ticked, BOM gone again")
}

// A copy item's tick-time check (zeroTextTabChanged) refuses on an unsure
// stamp and stays out of the way when the tab is sure and clean.
func TestTickBytesCopyItemZeroTextUnsure(t *testing.T) {
	r := newR77(t, func(r *r77Rig) {
		r.write("c.go", "package p\n\nfunc C() int {\n\treturn 1\n}\n")
	})
	cPath := filepath.Join(r.w.cfg.Root, "c.go")
	if err := os.WriteFile(cPath, []byte("package p\r\n\r\nfunc C() int {\r\n\treturn 2\r\n}\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.reload()
	var it *reviewdoc.Item
	for _, x := range r.w.rv.shown.Items {
		if x.NewPath == "c.go" {
			it = x
		}
	}
	if it == nil {
		t.Fatal("premise: no c.go item")
	}
	if err := r.w.Open(r.s.h, cPath, nil); err != nil {
		t.Fatal(err)
	}
	r.s.until("c.go open and clean", func() bool {
		tb := r.w.tabs["c.go"]
		return tb != nil && tb.doc != nil && tb.doc.OnDisk() && !tb.doc.Modified()
	})
	r.s.frame()
	snap := r.w.rv.code.src.Current()
	if !snap.NeedsTabGuard(it.Content) || !snap.HasCopy(it.Content) || snap.IsPastCap(it.Content) {
		t.Fatal("premise: not an unfolded within-cap copy item")
	}
	if r.w.zeroTextTabChanged(it) {
		t.Errorf("clean sure copy item counts changed at tick time")
	}
	if err := os.WriteFile(cPath, []byte("package p\r\n\r\nfunc C() int {\r\n\treturn 3\r\n}\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	doc := r.w.tabs["c.go"].doc
	doc.CheckDisk()
	if _, _, _, _, sure := doc.StampSure(); sure {
		t.Fatal("premise: a change on disk waiting, the tab is sure")
	}
	if !r.w.zeroTextTabChanged(it) {
		t.Errorf("copy item with an unsure tab counts unchanged at tick time")
	}
	if !r.w.changedFolded()[it.Content] {
		t.Errorf("copy item with an unsure tab counts unchanged in changedFolded")
	}
}
