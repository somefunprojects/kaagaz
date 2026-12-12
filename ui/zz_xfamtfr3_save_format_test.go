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

// TestZZXfamTfr3SaveNewLineEndingFormat checks the interaction between user
// Save (which writes buffer line endings without updating Document.format) and
// tabMoved / c.formats:
//
//  1. SaveInNewEOLFormatFalseTickAndMarkDone: a pure-LF file's live item func A
//     is ticked (or unticked), then the user converts func B (25 lines away) to
//     CRLF and saves while the review reload is held. Disk is now CRLF+MixedEOL,
//     a different buffer.Format than the LF load, yet SeenAs() still reports LF
//     so tabMoved returns sameFormat=true, keeping MarkDone / granting a tick.
//  2. ReloadAfterMixedEOLSaveRefusesHonestTick: after the review reloads that
//     saved MixedEOL file (c.formats learns the tab's stale LF format while
//     SeenAs == want), an agent writes an ordinary edit to func B in the exact
//     same MixedEOL format and merges cleanly (MergeDisk updates Document.format
//     to MixedEOL). tabMoved compares stale c.formats (LF) against SeenAs
//     (MixedEOL) and refuses an honest tick on func A (and drops MarkDone).
func TestZZXfamTfr3SaveNewLineEndingFormat(t *testing.T) {
	makeBody := func(a, b, bEOL string) string {
		head := "package p\n\nfunc A() int {\n\treturn " + a + "\n}\n" + strings.Repeat("\n", 25)
		tail := "func B() int {" + bEOL +
			"\tx := " + b + bEOL +
			"\ty := x + 1" + bEOL +
			"\tz := y + 1" + bEOL +
			"\treturn z" + bEOL +
			"}" + bEOL
		return head + tail
	}

	setupLF := func(t *testing.T) (*r77Rig, *reviewdoc.Item, string) {
		t.Helper()
		r := newR77(t, func(r *r77Rig) {
			r.write("a.go", makeBody("1", "10", "\n"))
		})
		p := filepath.Join(r.w.cfg.Root, "a.go")
		if err := os.WriteFile(p, []byte(makeBody("2", "10", "\n")), 0o644); err != nil {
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

	t.Run("SaveInNewEOLFormatKeepsMarkDone", func(t *testing.T) {
		r, it, _ := setupLF(t)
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

		// User converts func B's line endings to CRLF (making the file MixedEOL)
		// and saves while the review reload is held.
		tb := r.w.tabs["a.go"]
		saveText(t, r, tb, makeBody("2", "10", "\r\n"))
		for range 3 {
			r.s.frame()
		}
		if r.w.ReviewComposite().Doc != painted {
			t.Fatal("premise: held reload was painted")
		}

		if cur, _ := r.w.rv.shown.Item(it.Content); r.w.reviewedNow(cur) {
			t.Errorf("FALSE MarkDone: ticked live item func A stayed reviewedNow after user saved a.go with MixedEOL (LF->CRLF in func B)")
		}
	})

	t.Run("ReloadAfterMixedEOLSaveRefusesHonestTickOnSameFormatMerge", func(t *testing.T) {
		r, _, p := setupLF(t)
		tb := r.w.tabs["a.go"]

		// 1. User introduces a CRLF block in func B and saves (disk is now MixedEOL).
		saveText(t, r, tb, makeBody("2", "10", "\r\n"))

		// 2. Review reloads the saved MixedEOL file; frames run so c.formats learns
		//    the load's format from the open tab while SeenAs == want.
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
		if r.w.rv.code.src.Current().Drifted(it.Content) {
			t.Fatal("premise: live item drifted before edit")
		}

		painted := r.w.ReviewComposite().Doc
		_, release := p10finHoldReloads(t)
		defer release()

		// 3. Agent edits func B (10 -> 99) in the EXACT SAME MixedEOL format and
		//    the clean tab merges it.
		xfamtfb3MergeClean(t, tb.doc, p, []byte(makeBody("2", "99", "\r\n")))
		for range 3 {
			r.s.frame()
		}
		if r.w.ReviewComposite().Doc != painted {
			t.Fatal("premise: held reload was painted")
		}
		if r.w.rv.code.src.Current().Drifted(it.Content) {
			t.Fatal("premise: func A lines did not move")
		}

		// 4. Live item func A's lines did not drift and the file's format did NOT
		//    change between the load (MixedEOL) and the agent merge (MixedEOL):
		//    ticking func A must succeed.
		r.w.markItem(it)
		if cur, ok := r.w.rv.shown.Item(it.Content); !ok || cur.State != reviewdoc.Reviewed {
			t.Errorf("REFUSED HONEST TICK: live item func A refused after same-format (MixedEOL) merge following user's earlier MixedEOL save (%q)", r.w.Message())
		}
	})
}
