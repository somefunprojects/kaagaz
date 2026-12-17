package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// revCAFailSave makes rel fail a save with SaveFailed by making its folder read-only.
func revCAFailSave(t *testing.T, w *Workspace, s *surface, rel string) {
	t.Helper()
	dir := filepath.Join(w.cfg.Root, filepath.Dir(rel))
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	d := w.tabs[rel].doc
	rcEdit(t, d, d.Buf.Snapshot().Text().Len(), "unsaved\n")
	if !d.Save(false) {
		t.Fatalf("premise: save did not start for %s", rel)
	}
	s.settle()
	if st, _ := d.Status(); st != view.SaveFailed {
		t.Fatalf("premise: %s expected SaveFailed, got %v", rel, st)
	}
}

// revCAConflictDoc triggers a disk conflict on a doc in w.tabs (whether or not it has a file tab).
func revCAConflictDoc(t *testing.T, w *Workspace, s *surface, name string) {
	t.Helper()
	tb := w.tabs[name]
	if tb == nil {
		t.Fatalf("premise: %s not in w.tabs", name)
	}
	bs := tb.doc.Buf.Snapshot()
	n := bs.Text().Len()
	cs, err := change.New(n, change.Replace{Start: n, End: n, Text: "unsaved\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tb.doc.Buf.Apply(buffer.Tx{Actor: view.Human, Base: bs.Rev(), Changes: cs, Group: buffer.GroupNew}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w.cfg.Root, name), []byte("\x00\x01\x02 binary"), 0o644); err != nil {
		t.Fatal(err)
	}
	tb.doc.CheckDisk()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		s.frame()
		if tb.doc.DiskConflict() {
			break
		}
	}
	if !tb.doc.DiskConflict() {
		t.Fatalf("premise: no DiskConflict on %s", name)
	}
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && tb.lastNote != tb.doc.MergeNote(); time.Sleep(5 * time.Millisecond) {
		s.frame()
	}
	s.frame()
}

// 1. Agent state and link status with a named away warning:
// paintHeaders runs carryFileCounters inside the side loop (appending agent & linkK)
// BEFORE awayWarning() runs after the loop. Under paintHint's 0.55 cap, linkK or
// agent UNCERTAIN eats room first and chops or completely drops CONFLICT / SAVE FAILED
// even when the key line has room for all of them.
func TestZZRevConflictAwayWithLinkAndAgentStatus(t *testing.T) {
	t.Run("link_status_drops_away_conflict_at_W420", func(t *testing.T) {
		w, s := caHidden(t, "a.go")
		w.switchTo(s.h, paneLeft, w.fileTab(w.tabs["a.go"]))
		w.focusSide(s.h, paneRight)
		const link = "reconnecting since 14:05"
		w.SetLinkStatus(link)
		sp := &w.th.Space
		// At W=420, limit-x=376; link (192+18) + gap (22) + "a.go: CONFLICT" (112+18) = 362 <= 376.
		const W = float32(420)
		hint := cnHint(w, s, W)
		if visible(w.lay.body[paneLeft]) {
			t.Fatal("premise: a.go visible")
		}
		if !strings.Contains(hint, "CONFLICT") {
			t.Fatalf("W=%v (limit-x=%v): link status (%q) pushed away a.go's CONFLICT completely off the key line: %q", W, W-2*sp.Side, link, hint)
		}
	})

	t.Run("link_status_chops_away_conflict_at_W480", func(t *testing.T) {
		w, s := caHidden(t, "a.go")
		const link = "reconnecting since 14:05"
		w.SetLinkStatus(link)
		const W = float32(480)
		hint := cnHint(w, s, W)
		if !strings.Contains(hint, "CONFLICT") {
			t.Fatalf("W=%v: link status chopped away a.go's CONFLICT mid-word on the key line: %q", W, hint)
		}
	})

	t.Run("agent_uncertain_drops_away_conflict_at_W480", func(t *testing.T) {
		w, s := caHidden(t, "a.go")
		if _, err := w.cfg.Book.Add("a.go", comments.Selection{Start: 0, End: 1}, "check", comments.Human); err != nil {
			t.Fatal(err)
		}
		b, err := w.cfg.Book.Seal(comments.SealOptions{})
		if err != nil {
			t.Fatal(err)
		}
		for _, st := range []comments.DeliveryState{comments.Held, comments.Sending, comments.Uncertain} {
			if err := w.cfg.Book.SetDelivery(b.ID, comments.DeliveryUpdate{State: st, Target: "demo"}); err != nil {
				t.Fatal(err)
			}
		}
		agentText, _ := w.AgentLine()
		if !strings.Contains(agentText, "UNCERTAIN") {
			t.Fatalf("premise: AgentLine = %q, want UNCERTAIN", agentText)
		}
		const W = float32(480)
		hint := cnHint(w, s, W)
		if !strings.Contains(hint, "CONFLICT") {
			t.Fatalf("W=%v: agent UNCERTAIN (%q) chopped/dropped away a.go's CONFLICT: %q", W, agentText, hint)
		}
	})
}

// 2. Refusal short form (fitForm(max(room-need, 0))): room never subtracts
// prior items' dot widths (sp.Gap+sp.Mark) and room-need never subtracts msg's
// own dot width, so fitForm picks a wider form that draws dots and/or text past
// the left margin (and off the left edge X < 0).
func TestZZRevConflictAwayRefusalFormsDrawsPastLeftMargin(t *testing.T) {
	t.Run("no_conflict_msg_before_link_dot_past_left_margin", func(t *testing.T) {
		w, s := revCNWorkspace(t, map[string]string{"a.go": searchA, "b.go": "beta one\n"}, "a.go")
		if err := w.OpenMultibuffer(s.h, []string{"b.go:1"}); err != nil {
			t.Fatal(err)
		}
		s.settle()
		w.toReview(s.h)
		s.settle()
		w.cfg.Layout = LayoutFile
		w.focusSide(s.h, paneRight)
		const link = "reconnecting since 14:05"
		w.SetLinkStatus(link)
		forms := []string{
			"3 not shown: outside the workspace — open a file inside",
			"3 not shown: outside",
			"3 not shown",
		}
		sp := &w.th.Space
		// L0 chosen so room-need == w(forms[1]) exactly; fitForm omits msg's own dot,
		// pushing link's dot into the left margin (left edge X < sp.Side).
		L0 := w.width(forms[1]) + w.width(link) + sp.HeaderGap + sp.Gap + sp.Mark
		W := L0 + 2*sp.Side
		now := time.Now()
		w.msg, w.msgAt, w.msgForms = forms[0], now, forms
		c := &cnDotCanvas{}
		c.keep = true
		w.Frame(s.h, port.FrameInfo{Now: now, Size: port.Point{X: W, Y: 900}, Scale: 2}, c, testShaper{W: 8})
		hint := strings.Join(fcIn(&c.fcCanvas, w.lay.hint), "|")
		for _, dp := range c.dots {
			if dp.Y >= w.lay.hint.Min.Y && dp.Y < w.lay.hint.Max.Y {
				if dp.X-sp.Mark/2 < sp.Side {
					t.Fatalf("W=%v (Side=%v): dot left edge at X=%v inside left margin; hint=%q", W, sp.Side, dp.X-sp.Mark/2, hint)
				}
			}
		}
	})
}

// 3. Conflict or failed save in an open file held ONLY by a results tab or the review
// (no file tab — including after closing a conflicted file's tab while results still holds it).
func TestZZRevConflictAwayHeldOnlyByResultsOrReview(t *testing.T) {
	t.Run("conflict_in_results_held_file_while_on_other_file", func(t *testing.T) {
		w, s := revCNWorkspace(t, map[string]string{
			"a.go": searchA,
			"b.go": "beta one\nbeta two\n",
		})
		if err := w.OpenMultibuffer(s.h, []string{"b.go:1"}); err != nil {
			t.Fatal(err)
		}
		s.settle()
		if w.fileTab(w.tabs["b.go"]) != nil {
			t.Fatal("premise: b.go should be held by results only, not a file tab")
		}
		revCAConflictDoc(t, w, s, "b.go")
		w.cfg.Layout = LayoutFile
		w.focusSide(s.h, paneLeft) // a.go shown; results tab holding b.go is hidden
		hint := cnHint(w, s, 1100)
		if !strings.Contains(hint, "b.go: CONFLICT") {
			t.Fatalf("conflicted file b.go held only by hidden results tab (unsaved edits, DiskConflict=true) is silent on key line: %q", hint)
		}
	})

	t.Run("save_failed_in_results_held_file_while_on_other_file", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root writes into a read-only folder")
		}
		w, s := revCNWorkspace(t, map[string]string{
			"a.go":     searchA,
			"sub/b.go": "beta one\n",
		})
		if err := w.OpenMultibuffer(s.h, []string{"sub/b.go:1"}); err != nil {
			t.Fatal(err)
		}
		s.settle()
		if w.fileTab(w.tabs["sub/b.go"]) != nil {
			t.Fatal("premise: sub/b.go should be held by results only")
		}
		revCAFailSave(t, w, s, "sub/b.go")
		w.cfg.Layout = LayoutFile
		w.focusSide(s.h, paneLeft)
		hint := cnHint(w, s, 1100)
		if !strings.Contains(hint, "b.go: SAVE FAILED") {
			t.Fatalf("save-failed file sub/b.go held only by hidden results tab is silent on key line: %q", hint)
		}
	})

	t.Run("close_file_tab_while_results_still_holds_conflicted_doc", func(t *testing.T) {
		w, s := revCNWorkspace(t, map[string]string{
			"a.go": searchA,
			"b.go": "beta one\n",
		}, "b.go")
		if err := w.OpenMultibuffer(s.h, []string{"b.go:1"}); err != nil {
			t.Fatal(err)
		}
		s.settle()
		cnConflict(t, w, s, "b.go")
		// Closing b.go's file tab succeeds without prompting because the results tab still holds b.go.
		if err := w.CloseFile(s.h, "b.go"); err != nil {
			t.Fatalf("premise: CloseFile(b.go) while results holds it failed: %v", err)
		}
		s.settle()
		if w.tabs["b.go"] == nil || !w.tabs["b.go"].doc.DiskConflict() {
			t.Fatalf("premise: b.go should still be open and in DiskConflict")
		}
		w.cfg.Layout = LayoutFile
		w.focusSide(s.h, paneLeft) // a.go shown; b.go still open and conflicted in hidden results
		hint := cnHint(w, s, 1100)
		if !strings.Contains(hint, "b.go: CONFLICT") {
			t.Fatalf("after closing b.go's file tab while results still holds conflicted b.go, key line went silent: %q", hint)
		}
	})

	t.Run("conflict_in_review_held_file_with_no_file_tab", func(t *testing.T) {
		w, s := revCNWorkspace(t, map[string]string{
			"a.go": searchA,
			"b.go": "package b\nfunc B() {}\n",
		})
		if err := os.WriteFile(filepath.Join(w.cfg.Root, "b.go"), []byte("package b\nfunc B() {}\n// changed\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		w.Run(s.h, CmdReviewReload)
		s.settle()
		if w.tabs["b.go"] == nil || w.tabs["b.go"].holds == 0 || w.fileTab(w.tabs["b.go"]) != nil {
			t.Fatalf("premise: b.go should be held by review alone (tab=%v)", w.tabs["b.go"] != nil)
		}
		revCAConflictDoc(t, w, s, "b.go")
		w.cfg.Layout = LayoutFile
		w.focusSide(s.h, paneLeft) // a.go shown; review holding b.go is hidden
		hint := cnHint(w, s, 1100)
		if !strings.Contains(hint, "b.go: CONFLICT") {
			t.Fatalf("conflicted file b.go held only by hidden review tab (unsaved edits, DiskConflict=true) is silent on key line: %q", hint)
		}
	})
}

// 5. Refusal short form: in the HeaderGap-wide band where both shortest refusal
// and link status fit whole on the key line, need overcounts by one HeaderGap,
// keeping room at 0.55 and clipping link status.
func TestZZRevConflictAwayRefusalFormsClipsLinkInGapBand(t *testing.T) {
	w, s := revCNWorkspace(t, map[string]string{"a.go": searchA, "b.go": "beta one\n"}, "a.go")
	if err := w.OpenMultibuffer(s.h, []string{"b.go:1"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	w.toReview(s.h)
	s.settle()
	w.cfg.Layout = LayoutFile
	w.focusSide(s.h, paneRight)
	const link = "reconnecting since 14:05"
	w.SetLinkStatus(link)
	forms := []string{
		"3 not shown: outside the workspace — open a file inside",
		"3 not shown: outside",
		"3 not shown",
	}
	sp := &w.th.Space
	realBoth := w.width(forms[2]) + w.width(link) + sp.HeaderGap + 2*(sp.Gap+sp.Mark)
	L0 := realBoth + 12
	W := L0 + 2*sp.Side
	now := time.Now()
	w.msg, w.msgAt, w.msgForms = forms[0], now, forms
	draws, _ := revCNHintWithMsg(w, s, W, now)
	hint := strings.Join(draws, "|")
	if !strings.Contains(hint, link) || !strings.Contains(hint, forms[2]) {
		t.Fatalf("W=%v (L0=%v >= realBoth=%v): both short refusal and link fit whole, yet clipped: %q", W, L0, realBoth, hint)
	}
}
