package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// BIG 2 (Promise 2, ui/frame.go:1894, 1903-1905, 1985): when the current file
// w.cur is also awayT (e.g. a hard-linked file whose save failed with
// ErrNeedsOverwrite, setting BOTH SaveFailed and OverwriteOffered), suppressing
// fileNotes(w.cur.ed) wholesale hides the second distinct warning
// ("NOT crash-safe" / "overwrites in place (not crash-safe)") everywhere on the
// screen — in the Keys header, on the one-pane key line, and on a single side's
// key line (!handledAgent). At b4db43c9d it was shown in all three.
func TestZZRev1CA2HardlinkSaveFailedHidesNotCrashSafe(t *testing.T) {
	setup := func(t *testing.T) (*Workspace, *surface) {
		t.Helper()
		w, s := revCNWorkspace(t, map[string]string{
			"a.go": searchA,
			"b.go": "beta one\n",
		})
		if err := os.Link(filepath.Join(w.cfg.Root, "a.go"), filepath.Join(w.cfg.Root, "a.link")); err != nil {
			t.Fatal(err)
		}
		tb := w.tabs["a.go"]
		rcEdit(t, tb.doc, tb.doc.Buf.Snapshot().Text().Len(), "// edit\n")
		if !tb.doc.Save(false) {
			t.Fatal("premise: save did not start")
		}
		tb.doc.WaitSave()
		s.settle()
		st, _ := tb.doc.Status()
		if st != view.SaveFailed || !tb.doc.OverwriteOffered() {
			t.Fatalf("premise: status=%v overwriteOffered=%v", st, tb.doc.OverwriteOffered())
		}
		if n, warn := tb.ed.Notes(); !warn || !strings.Contains(n, "not crash-safe") {
			t.Fatalf("premise: expected not crash-safe in notes, got %q (warn=%v)", n, warn)
		}
		return w, s
	}

	onScreen := func(w *Workspace, s *surface, W float32) string {
		w.msg = ""
		c := fcFrame(w, s.h, time.Now(), port.Point{X: W, Y: 900})
		return strings.Join(fcIn(c, port.R(0, 0, W, 900)), "|")
	}

	t.Run("keys_tab_over_file", func(t *testing.T) {
		w, s := setup(t)
		w.openKeys(s.h)
		s.settle()
		if !w.focusIs(kindKeys) || w.cur != w.tabs["a.go"] {
			t.Fatalf("premise: Keys over a.go: %v", w.Focus())
		}
		for _, W := range []float32{1400, 900} {
			all := onScreen(w, s, W)
			if !strings.Contains(all, "NOT crash-safe") && !strings.Contains(all, "not crash-safe") {
				t.Fatalf("W=%v: Keys over hard-linked a.go hides the NOT crash-safe warning everywhere on screen: %q", W, all)
			}
		}
	})

	t.Run("one_pane_results_shown", func(t *testing.T) {
		w, s := setup(t)
		if err := w.OpenMultibuffer(s.h, []string{"b.go:1"}); err != nil {
			t.Fatal(err)
		}
		s.settle()
		w.cfg.Layout = LayoutFile
		w.focusSide(s.h, paneRight)
		for _, W := range []float32{1400, 900} {
			all := onScreen(w, s, W)
			if visible(w.lay.body[paneLeft]) {
				t.Fatalf("premise: a.go visible at W=%v", W)
			}
			if !strings.Contains(all, "NOT crash-safe") && !strings.Contains(all, "not crash-safe") {
				t.Fatalf("W=%v: one-pane Results over hidden hard-linked a.go hides NOT crash-safe everywhere on screen: %q", W, all)
			}
		}
	})

	t.Run("single_side_results_over_file", func(t *testing.T) {
		w, s := setup(t)
		if err := w.OpenMultibuffer(s.h, []string{"b.go:1"}); err != nil {
			t.Fatal(err)
		}
		s.settle()
		w.focusSide(s.h, paneRight)
		w.moveTab(s.h, paneLeft)
		s.settle()
		w.cfg.Layout = LayoutFile
		if w.fileSide() != noSide {
			t.Fatalf("premise: expected fs==noSide (!handledAgent), got %v", w.fileSide())
		}
		for _, W := range []float32{1400, 900} {
			all := onScreen(w, s, W)
			if !strings.Contains(all, "NOT crash-safe") && !strings.Contains(all, "not crash-safe") {
				t.Fatalf("W=%v: single-side Results over hard-linked a.go (!handledAgent) hides NOT crash-safe everywhere on screen: %q", W, all)
			}
		}
	})
}
