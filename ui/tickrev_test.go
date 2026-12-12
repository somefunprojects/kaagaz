package ui

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
	"github.com/somefunprojects/kaagaz/view/filestore"
)

// Tick from bytes, the tab's side (tabMoved): a tab whose disk bytes are not
// the load's refuses a live item only when their format moved; new bytes of
// the same format (a save or an agent's write elsewhere in the file) leave a
// live item's tick alone, as before (the review does not reload by itself,
// R61). These guard against a false "changed".

const trBOM = "\xEF\xBB\xBF"

// trRig loads a CRLF file with a BOM whose func A changed and func B did not,
// opens its tab (before the load when early), and returns the live item of
// func A.
func trRig(t *testing.T, early bool) (*r77Rig, *reviewdoc.Item, string) {
	t.Helper()
	body := func(a string) string {
		return trBOM + strings.ReplaceAll("package p\n\nfunc A() int {\n\treturn "+a+"\n}\n"+strings.Repeat("\n", 25)+"func B() int {\n\treturn 10\n}\n", "\n", "\r\n")
	}
	r := newR77(t, func(r *r77Rig) { r.write("a.go", body("1")) })
	p := filepath.Join(r.w.cfg.Root, "a.go")
	if err := os.WriteFile(p, []byte(body("2")), 0o644); err != nil {
		t.Fatal(err)
	}
	open := func() {
		if err := r.w.Open(r.s.h, p, nil); err != nil {
			t.Fatal(err)
		}
		r.s.until("a.go open and clean", func() bool {
			tb := r.w.tabs["a.go"]
			return tb != nil && tb.doc != nil && tb.doc.OnDisk() && !tb.doc.Modified()
		})
		r.s.frame()
	}
	if early {
		open()
	}
	r.reload()
	if !early {
		open()
	}
	var it *reviewdoc.Item
	for _, x := range r.w.rv.shown.Items {
		if x.NewPath == "a.go" {
			it = x
		}
	}
	if it == nil {
		t.Fatal("premise: no a.go item")
	}
	if snap := r.w.rv.code.src.Current(); snap.NeedsTabGuard(it.Content) {
		t.Fatal("premise: a live item")
	}
	if f := r.w.tabs["a.go"].doc.Buf.Snapshot().Format(); !f.BOM || f.EOL != buffer.CRLF {
		t.Fatalf("premise: the tab reads a BOM and CRLF, got %+v", f)
	}
	return r, it, p
}

func trTicks(t *testing.T, r *r77Rig, it *reviewdoc.Item) {
	t.Helper()
	r.w.markItem(it)
	if cur, ok := r.w.rv.shown.Item(it.Content); !ok || cur.State != reviewdoc.Reviewed {
		t.Fatalf("an honest tick refused: %q", r.w.Message())
	}
}

// TestTickRevSameBytesTick: a clean tab holding the load's bytes (a BOM,
// CRLF) ticks, opened before the load or after it.
func TestTickRevSameBytesTick(t *testing.T) {
	for _, early := range []bool{true, false} {
		t.Run(map[bool]string{true: "OpenedBefore", false: "OpenedAfter"}[early], func(t *testing.T) {
			r, it, _ := trRig(t, early)
			trTicks(t, r, it)
		})
	}
}

// TestTickRevNewBytesSameFormatKeepLiveTick: after the person saves an edit
// of func B, or an agent's write of it merges into the clean tab, in the
// file's format, func A's live item still ticks, and a ticked one stays
// done (its lines are the load's, its bytes' format too).
func TestTickRevNewBytesSameFormatKeepLiveTick(t *testing.T) {
	for _, how := range []string{"Saved", "Merged"} {
		t.Run(how, func(t *testing.T) {
			r, it, p := trRig(t, false)
			tb := r.w.tabs["a.go"]
			before, _, _ := tb.doc.SeenAs()
			s0 := tb.doc.Buf.Snapshot()
			txt := s0.Text().String()
			at := strings.Index(txt, "return 10")
			if how == "Saved" {
				cs, err := change.New(s0.Text().Len(), change.Replace{Start: at, End: at + len("return 10"), Text: "return 99"})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := tb.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s0.Rev(), Changes: cs}); err != nil {
					t.Fatal(err)
				}
				if !tb.doc.Save(false) {
					t.Fatal("premise: the save did not start")
				}
				deadline := time.Now().Add(20 * time.Second)
				r.s.until("the save", func() bool {
					h, _, _ := tb.doc.SeenAs()
					_, _, mod, _, sure := tb.doc.StampSure()
					return h != before && !mod && sure || time.Now().After(deadline)
				})
			} else {
				edited := trBOM + strings.Replace(txt, "return 10", "return 99", 1) // the text keeps its CRLF
				xfamtfb3MergeClean(t, tb.doc, p, []byte(edited))
			}
			if h, f, _ := tb.doc.SeenAs(); h == before || !f.BOM || f.EOL != buffer.CRLF {
				t.Fatalf("premise: new bytes in the same format, got %+v", f)
			}
			for range 3 {
				r.s.frame()
			}
			if r.w.rv.code.src.Current().Drifted(it.Content) {
				t.Fatal("premise: func A's lines did not move")
			}
			trTicks(t, r, it)
			for range 3 {
				r.s.frame()
			}
			if cur, _ := r.w.rv.shown.Item(it.Content); !r.w.reviewedNow(cur) {
				t.Error("a ticked live item is not done after new bytes of the same format")
			}
		})
	}
}

// trStaleStore answers reads and looks of the file with what it held when
// made: the tab stays behind the disk (a look not yet taken).
type trStaleStore struct {
	filestore.Store
	data []byte
	id   filestore.Identity
}

func (s *trStaleStore) Read(context.Context, string) ([]byte, filestore.Identity, error) {
	return bytes.Clone(s.data), s.id, nil
}

func (s *trStaleStore) Stat(context.Context, string) (filestore.Identity, error) { return s.id, nil }

func (s *trStaleStore) Watch(string, func(filestore.Identity)) (func(), error) {
	return func() {}, filestore.ErrNoWatch
}

// TestTickRevTabOpenedBeforeLoadInOtherFormatRefuses: a clean tab opened
// before the load, holding the file without a BOM, while the load read it
// with one (same text): the tab never held the load's bytes, and its
// format is not theirs (learned from the load's own bytes), so the live
// item does not tick. The tab's store is held behind the disk (a reload
// may bring the BOM in first: the reviewer's
// TestZZXfamtfb3TabOpenedBeforeLoadFormatChangeFalseTick premise can lose
// that race).
func TestTickRevTabOpenedBeforeLoadInOtherFormatRefuses(t *testing.T) {
	r := newR77(t, func(r *r77Rig) { r.write("a.go", "package p\n\nfunc A() int {\n\treturn 1\n}\n") })
	inRank(r.w) // the a.go item it ticks is the last of a.go's in the rank
	r.s.settle()
	p := filepath.Join(r.w.cfg.Root, "a.go")
	plain := "package p\n\nfunc A() int {\n\treturn 2\n}\n"
	if err := os.WriteFile(p, []byte(plain), 0o644); err != nil {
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
	if err := os.WriteFile(p, []byte(trBOM+plain), 0o644); err != nil {
		t.Fatal(err)
	}
	r.reload()
	if _, _, mod, f, sure := tb.doc.StampSure(); mod || !sure || f.BOM {
		t.Fatalf("premise: the tab brought the BOM in (mod=%v sure=%v bom=%v)", mod, sure, f.BOM)
	}
	var it *reviewdoc.Item
	for _, x := range r.w.rv.shown.Items {
		if x.NewPath == "a.go" {
			it = x
		}
	}
	if it == nil || r.w.rv.code.src.Current().NeedsTabGuard(it.Content) {
		t.Fatal("premise: a live a.go item")
	}
	r.w.markItem(it)
	if cur, ok := r.w.rv.shown.Item(it.Content); ok && cur.State == reviewdoc.Reviewed {
		t.Errorf("FALSE TICK: a tab without the BOM the load read ticked (%q)", r.w.Message())
	}
}
