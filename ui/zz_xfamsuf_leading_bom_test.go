package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZXfamSufLeadingBOMSaveKeepsMarkDone checks what happens when the user
// inserts a leading UTF-8 BOM (\uFEFF) at byte 0 of a no-BOM file and saves:
// disk now starts with 0xEF 0xBB 0xBF (BOM: true when opened), yet FormatAs
// preserves d.format.BOM=false, so SeenAs still reports BOM:false.
//  1. A ticked live item whose lines did not drift keeps MarkDone (false Done).
//  2. After a review reload and an agent's same-format (BOM) merge, tabMoved
//     compares c.formats (learned BOM:false) against SeenAs (BOM:true) and
//     refuses an honest tick.
func TestZZXfamSufLeadingBOMSaveKeepsMarkDone(t *testing.T) {
	makeBody := func(prefix, a, b string) string {
		head := prefix + "package p\n" + strings.Repeat("\n", 25) +
			"func A() int {\n\treturn " + a + "\n}\n" + strings.Repeat("\n", 25)
		tail := "func B() int {\n\tx := " + b + "\n\treturn x\n}\n"
		return head + tail
	}

	setup := func(t *testing.T) (*r77Rig, *reviewdoc.Item, string) {
		t.Helper()
		r := newR77(t, func(r *r77Rig) {
			r.write("a.go", makeBody("", "1", "10"))
		})
		p := filepath.Join(r.w.cfg.Root, "a.go")
		if err := os.WriteFile(p, []byte(makeBody("", "2", "10")), 0o644); err != nil {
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
		r.s.frame()
		var it *reviewdoc.Item
		for _, x := range r.w.rv.shown.Items {
			if x.NewPath == "a.go" {
				it = x
				break
			}
		}
		if it == nil || r.w.rv.code.src.Current().NeedsTabGuard(it.Content) {
			t.Fatal("premise: expected live a.go item")
		}
		return r, it, p
	}

	saveText := func(t *testing.T, r *r77Rig, tb *tab, want string) {
		t.Helper()
		before, _, _ := tb.doc.SeenAs()
		s0 := tb.doc.Buf.Snapshot()
		cs, err := change.New(s0.Text().Len(), change.Replace{Start: 0, End: s0.Text().Len(), Text: want})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tb.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: s0.Rev(), Changes: cs}); err != nil {
			t.Fatal(err)
		}
		if !tb.doc.Save(false) {
			t.Fatal("premise: save did not start")
		}
		deadline := time.Now().Add(20 * time.Second)
		r.s.until("save completes", func() bool {
			h, _, _ := tb.doc.SeenAs()
			_, _, mod, _, sure := tb.doc.StampSure()
			return h != before && !mod && sure || time.Now().After(deadline)
		})
		if h, _, _ := tb.doc.SeenAs(); h == before {
			t.Fatal("premise: save did not update SeenAs")
		}
	}

	t.Run("SaveLeadingBOMKeepsMarkDone", func(t *testing.T) {
		r, it, p := setup(t)
		r.w.markItem(it)
		for range 3 {
			r.s.frame()
		}
		if cur, _ := r.w.rv.shown.Item(it.Content); !r.w.reviewedNow(cur) {
			t.Fatal("premise: func A not reviewedNow after tick")
		}
		painted := r.w.ReviewComposite().Doc
		_, release := p10finHoldReloads(t)
		defer release()

		tb := r.w.tabs["a.go"]
		saveText(t, r, tb, makeBody("\ufeff", "2", "10"))
		for range 3 {
			r.s.frame()
		}
		if r.w.ReviewComposite().Doc != painted {
			t.Fatal("premise: held reload was painted")
		}
		raw, err := os.ReadFile(p)
		if err != nil || len(raw) < 3 || raw[0] != 0xEF || raw[1] != 0xBB || raw[2] != 0xBF {
			t.Fatalf("premise: file on disk does not start with UTF-8 BOM")
		}
		if cur, _ := r.w.rv.shown.Item(it.Content); r.w.reviewedNow(cur) {
			t.Errorf("FALSE MarkDone: ticked live item func A stayed reviewedNow after user saved a.go with a leading UTF-8 BOM")
		}
	})

	t.Run("ReloadAfterLeadingBOMSaveRefusesHonestTickOnSameFormatMerge", func(t *testing.T) {
		r, _, p := setup(t)
		tb := r.w.tabs["a.go"]

		saveText(t, r, tb, makeBody("\ufeff", "2", "10"))
		r.reload()
		for range 3 {
			r.s.frame()
		}
		var it *reviewdoc.Item
		for _, x := range r.w.rv.shown.Items {
			if x.NewPath == "a.go" && strings.Contains(x.Head, "func A") {
				it = x
				break
			}
		}
		if it == nil {
			for _, x := range r.w.rv.shown.Items {
				if x.NewPath == "a.go" && !r.w.rv.code.src.Current().NeedsTabGuard(x.Content) {
					it = x
					break
				}
			}
		}
		if it == nil {
			t.Fatal("premise: no live a.go item after reload")
		}
		painted := r.w.ReviewComposite().Doc
		_, release := p10finHoldReloads(t)
		defer release()

		// Agent edits func B keeping the UTF-8 BOM on disk; clean tab merges.
		xfamtfb3MergeClean(t, tb.doc, p, []byte(makeBody("\ufeff", "2", "99")))
		for range 3 {
			r.s.frame()
		}
		if r.w.ReviewComposite().Doc != painted {
			t.Fatal("premise: held reload was painted")
		}
		if r.w.rv.code.src.Current().Drifted(it.Content) {
			t.Fatal("premise: func A drifted")
		}
		r.w.markItem(it)
		if cur, ok := r.w.rv.shown.Item(it.Content); !ok || cur.State != reviewdoc.Reviewed {
			t.Errorf("REFUSED HONEST TICK: live item func A refused after same-format BOM merge following leading-BOM save (%q)", r.w.Message())
		}
	})
}
