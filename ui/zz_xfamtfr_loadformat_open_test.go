package ui

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
)

// TestZZXfamTfrGitCleanedLoadFormatFailsOpen checks that a clean tab opened
// before the load in LF without a BOM refuses ticks when the review loads a
// git-cleaned CRLF+BOM version of the file (.gitattributes "*.go text").
//
// When git cleans CRLF->LF (fromgit.go rawSums), TargetSum(p) returns the
// SHA-256 of the raw CRLF+BOM bytes on disk while fc.New.Data holds git's
// cleaned LF+BOM bytes. loadFormat requires SumOf(fc.New.Data) == want, returns
// known=false, and tabMoved returns formatMoved=false (fail open).
func TestZZXfamTfrGitCleanedLoadFormatFailsOpen(t *testing.T) {
	r := newR77(t, func(r *r77Rig) {
		r.write(".gitattributes", "*.go text\n")
		r.write("a.go", "package p\n\nfunc A() int {\n\treturn 1\n}\n")
	})
	p := filepath.Join(r.w.cfg.Root, "a.go")
	plainLF := "package p\n\nfunc A() int {\n\treturn 2\n}\n"
	if err := os.WriteFile(p, []byte(plainLF), 0o644); err != nil {
		t.Fatal(err)
	}
	r.reload()

	if err := r.w.Open(r.s.h, p, nil); err != nil {
		t.Fatal(err)
	}
	r.s.until("a.go open and clean", func() bool {
		tb := r.w.tabs["a.go"]
		return tb != nil && tb.doc != nil && tb.doc.OnDisk() && !tb.doc.Modified()
	})
	tb := r.w.tabs["a.go"]
	data, id, err := tb.doc.Store.Read(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	orig := tb.doc.Store
	tb.doc.Store = &trStaleStore{Store: orig, data: data, id: id}
	defer func() { tb.doc.Store = orig }()

	// Disk moves to CRLF + UTF-8 BOM while the tab stays on LF without BOM.
	bomCRLF := trBOM + "package p\r\n\r\nfunc A() int {\r\n\treturn 2\r\n}\r\n"
	if err := os.WriteFile(p, []byte(bomCRLF), 0o644); err != nil {
		t.Fatal(err)
	}
	r.reload()

	if _, _, mod, f, sure := tb.doc.StampSure(); mod || !sure || f.BOM {
		t.Fatalf("premise: expected tab clean, sure, no BOM; got mod=%v sure=%v fmt=%+v", mod, sure, f)
	}
	var it *reviewdoc.Item
	for _, x := range r.w.rv.shown.Items {
		if x.NewPath == "a.go" {
			it = x
			break
		}
	}
	if it == nil {
		t.Fatal("premise: no a.go item")
	}

	r.w.markItem(it)
	if cur, ok := r.w.rv.shown.Item(it.Content); ok && cur.State == reviewdoc.Reviewed {
		t.Errorf("FALSE TICK: live item a.go ticked while tab holds LF without BOM and review loaded git-cleaned CRLF+BOM (%q)", r.w.Message())
	}
}
