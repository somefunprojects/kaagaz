package ui

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/somefunprojects/kaagaz/review/reviewdoc"
	"github.com/somefunprojects/kaagaz/view"
)

// TestZZXfamTfr3BehindABAGrantsFalseTick checks that a within-cap copy or
// zero-text item whose open tab lagged at V1 when load L2 began (reading V2 in
// the same format) cannot be ticked—and does not keep MarkDone—after the tab
// brings in V2 and then moves back to V1 (an agent reverting or looping) before
// the review reloads.
//
// tabMoved computes behind = (startSeen[name] == tabSeen{e.seen, e.hashed,
// e.onDisk}), which cannot distinguish "never caught up to V2" from "caught up
// to V2 and then reverted to V1".
func TestZZXfamTfr3BehindABAGrantsFalseTick(t *testing.T) {
	t.Run("ZeroTextABA", func(t *testing.T) {
		for _, ticked := range []bool{false, true} {
			name := "UntickedFalseTick"
			if ticked {
				name = "TickedKeepsMarkDone"
			}
			t.Run(name, func(t *testing.T) {
				v1 := "package p\n\nfunc M() int {\n\treturn 1\n}\n"
				v2 := "package p\n\nfunc M() int {\n\treturn 2\n}\n"
				r := newR77(t, func(r *r77Rig) {
					r.write("m.go", v1)
				})
				mPath := filepath.Join(r.w.cfg.Root, "m.go")
				if err := os.Chmod(mPath, 0o755); err != nil {
					t.Fatal(err)
				}
				r.reload()

				// Open m.go holding V1 (clean, sure).
				if err := r.w.Open(r.s.h, mPath, nil); err != nil {
					t.Fatal(err)
				}
				r.s.until("m.go open in V1", func() bool {
					tb := r.w.tabs["m.go"]
					return tb != nil && tb.doc != nil && tb.doc.OnDisk() && !tb.doc.Modified()
				})
				r.s.frame()

				// Hold the tab's store at V1 so startSeen[L2]["m.go"] records V1
				// while disk moves to V2 and review loads V2.
				tb := r.w.tabs["m.go"]
				data, id, err := tb.doc.Store.Read(context.Background(), mPath)
				if err != nil {
					t.Fatal(err)
				}
				orig := tb.doc.Store
				tb.doc.Store = &trStaleStore{Store: orig, data: data, id: id}
				if err := os.WriteFile(mPath, []byte(v2), 0o755); err != nil {
					tb.doc.Store = orig
					t.Fatal(err)
				}
				r.reload()
				tb.doc.Store = orig

				var it *reviewdoc.Item
				for _, x := range r.w.rv.shown.Items {
					if x.NewPath == "m.go" && r.w.rv.code.src.Current().NeedsTabGuard(x.Content) {
						it = x
						break
					}
				}
				if it == nil {
					t.Fatal("premise: no guarded m.go item")
				}
				if snap := r.w.rv.code.src.Current(); snap.IsPastCap(it.Content) {
					t.Fatal("premise: expected within-cap guarded item")
				}

				paintedLedger := r.w.ReviewComposite().Doc.Ledger
				_, release := p10finHoldReloads(t)
				defer release()

				// Tab catches up to V2 (the load's bytes).
				xfamtfbMergeClean(t, tb.doc, mPath, []byte(v2))
				for range 3 {
					r.s.frame()
				}
				if ticked {
					r.w.markItem(it)
					for range 3 {
						r.s.frame()
					}
					if cur, _ := r.w.rv.shown.Item(it.Content); !r.w.reviewedNow(cur) {
						t.Fatal("premise: m.go guarded item not reviewedNow after tick")
					}
				}

				// Agent reverts m.go on disk back to V1 and the clean tab merges V1
				// while the review still shows V2.
				xfamtfbMergeClean(t, tb.doc, mPath, []byte(v1))
				for range 3 {
					r.s.frame()
				}
				if r.w.ReviewComposite().Doc.Ledger != paintedLedger {
					t.Fatal("premise: held reload was painted")
				}

				if !ticked {
					r.w.markItem(it)
					if cur, ok := r.w.rv.shown.Item(it.Content); ok && cur.State == reviewdoc.Reviewed {
						t.Errorf("FALSE TICK: m.go guarded item ticked over load V2 after tab moved V1->V2->V1 (%q)", r.w.Message())
					}
				} else {
					if cur, _ := r.w.rv.shown.Item(it.Content); r.w.reviewedNow(cur) {
						t.Errorf("FALSE MarkDone: ticked m.go guarded item stayed reviewedNow over load V2 after tab moved V1->V2->V1")
					}
				}
			})
		}
	})

	t.Run("WithinCapCopyABA", func(t *testing.T) {
		for _, ticked := range []bool{false, true} {
			name := "UntickedFalseTick"
			if ticked {
				name = "TickedKeepsMarkDone"
			}
			t.Run(name, func(t *testing.T) {
				v1 := []byte("line 2 \xff\n")
				v2 := []byte("line 3 \xff\n")
				r := newR77(t, func(r *r77Rig) {
					r.write("c.txt", "line 1\n")
				})
				cPath := filepath.Join(r.w.cfg.Root, "c.txt")
				if err := os.WriteFile(cPath, v1, 0o644); err != nil {
					t.Fatal(err)
				}
				r.reload()

				if err := r.w.Open(r.s.h, cPath, nil); err != nil {
					t.Fatal(err)
				}
				r.s.until("c.txt open in V1", func() bool {
					tb := r.w.tabs["c.txt"]
					return tb != nil && tb.doc != nil && tb.doc.OnDisk() && !tb.doc.Modified()
				})
				r.s.frame()

				tb := r.w.tabs["c.txt"]
				data, id, err := tb.doc.Store.Read(context.Background(), cPath)
				if err != nil {
					t.Fatal(err)
				}
				orig := tb.doc.Store
				tb.doc.Store = &trStaleStore{Store: orig, data: data, id: id}
				if err := os.WriteFile(cPath, v2, 0o644); err != nil {
					tb.doc.Store = orig
					t.Fatal(err)
				}
				r.reload()
				tb.doc.Store = orig

				var it *reviewdoc.Item
				for _, x := range r.w.rv.shown.Items {
					if x.NewPath == "c.txt" {
						it = x
						break
					}
				}
				if it == nil {
					t.Fatal("premise: no c.txt item")
				}
				if snap := r.w.rv.code.src.Current(); !snap.NeedsTabGuard(it.Content) || !snap.HasCopy(it.Content) || snap.IsPastCap(it.Content) {
					t.Fatalf("premise: expected within-cap copy item, got guard=%v copy=%v pastCap=%v",
						snap.NeedsTabGuard(it.Content), snap.HasCopy(it.Content), snap.IsPastCap(it.Content))
				}

				paintedLedger := r.w.ReviewComposite().Doc.Ledger
				_, release := p10finHoldReloads(t)
				defer release()

				// Tab catches up to V2 via Reload (read-only invalid UTF-8).
				tb.doc.CheckDisk()
				tb.doc.Reload()
				r.s.until("c.txt reloaded V2", func() bool {
					_, onDisk, mod, _, sure := tb.doc.StampSure()
					return onDisk && !mod && sure && !tb.doc.Busy() && tb.doc.Buf.Snapshot().Text().String() == "line 3 \ufffd\n"
				})
				for range 3 {
					r.s.frame()
				}
				if ticked {
					sec := it.Section()
					ff3PressSectionBox(t, r.w, r.s, sec)
					if box := sectionBoxOf(t, r.w, sec); box != view.MarkDone {
						t.Fatalf("premise: section box is %v, want MarkDone", box)
					}
				}

				// Agent reverts c.txt back to V1 and tab reloads V1.
				if err := os.WriteFile(cPath, v1, 0o644); err != nil {
					t.Fatal(err)
				}
				tb.doc.CheckDisk()
				tb.doc.Reload()
				r.s.until("c.txt reloaded V1", func() bool {
					_, onDisk, mod, _, sure := tb.doc.StampSure()
					return onDisk && !mod && sure && !tb.doc.Busy() && tb.doc.Buf.Snapshot().Text().String() == "line 2 \ufffd\n"
				})
				for range 3 {
					r.s.frame()
				}
				if r.w.ReviewComposite().Doc.Ledger != paintedLedger {
					t.Fatal("premise: held reload was painted")
				}

				if !ticked {
					r.w.markItem(it)
					if cur, ok := r.w.rv.shown.Item(it.Content); ok && cur.State == reviewdoc.Reviewed {
						t.Errorf("FALSE TICK: within-cap copy item c.txt ticked over load V2 after tab moved V1->V2->V1 (%q)", r.w.Message())
					}
				} else {
					if box := sectionBoxOf(t, r.w, it.Section()); box == view.MarkDone {
						t.Errorf("FALSE MarkDone: ticked within-cap copy item c.txt kept MarkDone over load V2 after tab moved V1->V2->V1")
					}
				}
			})
		}
	})
}
