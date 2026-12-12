package ui

// rev-calib, promise 2 past the cap of live files: a read-only copy is the
// disk's text, and a file's bytes need not be UTF-8.

import (
	"fmt"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/ui/mbuf"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/wire"
)

func revcalibMany(last string) (map[string]string, []wire.LookupHit) {
	const src = "package a\n\nfunc Helper() {}\n// four\n"
	files := map[string]string{"a.go": defSrc}
	var hits []wire.LookupHit
	for i := range mbuf.DefaultMaxFiles {
		p := fmt.Sprintf("f%02d.go", i)
		files[p] = src
		hits = append(hits, lineHit(p, 3, src))
	}
	files["z.go"] = last
	return files, hits
}

// BIG, older: a copy's Check compares the disk's hash alone, also for a line
// gopls counted in a fed buffer (ui/definition.go, defExcerpts).
func TestZZRevcalibBufferLineIsNeverShownInTheDiskCopy(t *testing.T) {
	const disk = "package a\n\nfunc Helper() {}\n// four on the disk\n"
	files, hits := revcalibMany(disk)
	r := newDefRigOf(t, files)
	r.openTab("z.go")
	z := r.w.tabs["z.go"]
	z.ed.ReplaceText(0, 0, "// typed\n")
	r.frame()
	a := r.click("Helper")
	h := lineHit("z.go", 4, disk)
	h.Fed = int64(z.doc.Buf.Snapshot().Rev())
	a.answer <- wire.LookupResult{Layer: wire.LayerGopls, Groups: []wire.HitGroup{{Hits: append(hits, h)}}}
	r.settle()
	if !strings.HasSuffix(r.w.Message(), "definitions of Helper") {
		t.Fatalf("setup: %q", r.w.Message())
	}
	for range 4 { // undone to clean: it counts against the cap now (the history's undo: manager ruling, fix-undo)
		if z.doc.Modified() {
			if _, err := z.doc.Hist.Undo(view.Human); err != nil {
				t.Fatal(err)
			}
		}
	}
	if z.doc.Modified() {
		t.Fatal("setup: not clean")
	}
	r.w.listResults().m.Rebuild() // as any read that lands does, or back to this multibuffer
	r.settle()
	snap := r.w.listResults().m.Snapshot()
	for i := range snap.Len() {
		it := snap.Item(i)
		if it.Text == nil || r.w.listResults().m.PathOf(it.ID) != "z.go" {
			continue
		}
		bs := it.Text.Doc.Buf.Snapshot()
		win, ok := it.Text.Window(bs)
		if !ok {
			continue
		}
		got := bs.Text().Slice(bs.Text().LineStart(win.First), bs.Text().LineEnd(win.Last)).String()
		if !strings.Contains(got, "func Helper") {
			t.Fatalf("shown as a definition of Helper in z.go: %q (strip %q)", got, r.w.Message())
		}
	}
}

// BIG, older: a copy past the cap gives the file's bytes to NewDocument,
// which panics on bytes that are no UTF-8 (ui/mbuf/mb.go, code).
func TestZZRevcalibDefinitionInAnInvalidUTF8CopyDoesNotPanic(t *testing.T) {
	const bad = "package a\n\nfunc Helper() {} // caf\xe9\n"
	files, hits := revcalibMany(bad)
	r := newDefRigOf(t, files)
	a := r.click("Helper")
	a.answer <- wire.LookupResult{Layer: wire.LayerIndex, Groups: []wire.HitGroup{{Hits: append(hits, lineHit("z.go", 3, bad))}}}
	r.w.cfg.Strict = false // counted, as the live editor counts them
	defer func() {
		if p := recover(); p != nil {
			t.Fatalf("a definition past the cap panicked: %v", p)
		}
	}()
	r.settle()
	if n, last := r.w.Panics(); n > 0 {
		t.Fatalf("a definition past the cap panicked %d times: %s", n, last)
	}
}
