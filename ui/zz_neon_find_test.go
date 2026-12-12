package ui

import (
	"context"
	"runtime"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
)

// 1: Find in a multibuffer when a match is in a folded file:
// selectMatch calls mbReveal (which rebuilds MB's snapshot) and then immediately
// calls list.FocusItem and list.EditorOf on the list's stale snapshot where
// it.Folded is still true. EditorOf returns nil, so FocusItem does nothing and
// the match is neither focused nor selected; typing after Esc edits the old file.
func TestZZNeonFindMultibufferFoldedSelectsMatch(t *testing.T) {
	files := map[string]string{
		"a.go": "alpha\n",
		"b.go": "one\nbeta two\n",
		"c.go": "three\nbeta four\n",
	}
	w, s := newFind(t, files)
	if err := w.OpenMultibuffer(s.h, []string{"b.go:2-2", "c.go:2-2"}); err != nil {
		t.Fatal(err)
	}
	s.settle()
	// Fold c.go in the multibuffer.
	var cHead int
	for _, hd := range w.listResults().m.Heads() {
		if strings.Contains(hd.Key, "c.go") {
			cHead = int(hd.ID)
		}
	}
	if cHead == 0 {
		t.Fatalf("no head for c.go in %+v", w.listResults().m.Heads())
	}
	w.mbFold(s.h, w.listResults(), true, w.listResults().m.Heads()[1].ID)
	// Focus results pane and b.go's excerpt, then paint a frame so list.snap sees c.go folded.
	w.setFocus(s.h, paneRight)
	w.listResults().list.FocusItem(paneHost{s.h}, w.listResults().m.Snapshot().Item(1).ID)
	s.frame()

	// Open Find in the multibuffer and search for "beta".
	s.chord('f', 0)
	s.typ("beta")
	s.frame()
	if got := w.FindCount(); got != "1 of 2" {
		t.Fatalf("count %q, want 1 of 2", got)
	}
	// Step to match 2 (in folded c.go), then press Esc to close Find and edit it.
	s.press(port.KeyEnter, 0)
	s.press(port.KeyEscape, 0)
	s.frame()

	id, ed := w.listResults().list.Focused()
	if got := w.listResults().m.PathOf(id); got != "c.go" {
		t.Fatalf("after stepping to match in folded c.go and pressing Esc: focused excerpt is %q (id=%d), want c.go", got, id)
	}
	if ed == nil {
		t.Fatal("focused editor is nil")
	}
	r := ed.Selections().Main()
	if got := ed.TextView().Text.Slice(r.From(), r.To()).String(); got != "beta" {
		t.Fatalf("selection in c.go is %q, want %q", got, "beta")
	}
}

// 2: CmdFindPrevious (cmd-shift-G) with the find box closed when the caret is
// after the last match falsely reports "wrapped to bottom".
func TestZZNeonFindPreviousNoFalseWrap(t *testing.T) {
	text := "foo bar foo\n" // matches at 0..3 and 8..11
	w, s := newFind(t, map[string]string{"a.go": text})
	s.chord('f', 0)
	s.typ("foo")
	s.press(port.KeyEscape, 0)
	// Place caret at the end of the file (offset 12, after match 2 at 8..11).
	w.cur.ed.SelectRange(s.h, len(text), len(text))
	s.frame()

	// Find Previous with the box closed: match 2 (8..11) is directly before the caret.
	s.chord('g', port.ModShift)
	s.frame()
	if got := w.FindCount(); got != "2 of 2" {
		t.Fatalf("Find Previous from end of file said %q, want %q (no wrap occurred)", got, "2 of 2")
	}
}

// 3: Typing a query whose current match is off-screen calls RevealOffset (sets
// e.revealOn = true). If the user closes Find by clicking an on-screen line
// before the next frame, the stale RevealOffset still scrolls the viewport away.
func TestZZNeonFindRevealCancelledOnClick(t *testing.T) {
	text := "top line\n" + strings.Repeat("filler\n", 300) + "needle\n" + strings.Repeat("filler\n", 300)
	w, s := newFind(t, map[string]string{"a.go": text})
	if top := w.cur.ed.TopLine(); top != 0 {
		t.Fatalf("initial top line %d, want 0", top)
	}
	s.chord('f', 0)
	s.typ("needle") // calls RevealOffset(line 301) without painting a frame yet
	// User clicks an on-screen line (near the top of the file pane), closing Find.
	click := port.Point{X: w.fileRect().Min.X + 80, Y: w.fileRect().Min.Y + 40}
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: click, Clicks: 1})
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: click})
	s.frame()
	if w.inp != nil {
		t.Fatalf("Find box still open after clicking file")
	}
	if top := w.cur.ed.TopLine(); top != 0 {
		t.Fatalf("viewport scrolled to line %d after closing Find by clicking on-screen line 1 (want 0)", top)
	}
}

// 4: Opening Quick Open from the Keys tab and then pressing cmd-F (or ctrl-G)
// bypasses the Keys tab guard because keysFocused() returns nil while w.inp != nil.
func TestZZNeonKeysTabQuickOpenAllowsFindAndGoto(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc})
	w.Run(s.h, CmdKeysList)
	s.frame()
	if w.Focus() != "keys" {
		t.Fatalf("expected keys tab focused, got %q", w.Focus())
	}
	// Quick Open is allowed from the Keys tab.
	s.chord('p', 0)
	s.frame()
	if w.Focus() != "open" {
		t.Fatalf("expected quick open focused, got %q", w.Focus())
	}
	// Now press cmd-F while the Keys tab is still what the pane shows.
	s.chord('f', 0)
	s.frame()
	if w.inp != nil && w.inp.kind == inputFind {
		t.Fatalf("Find opened over the Keys tab (Focus=%q, count=%q) instead of being refused", w.Focus(), w.FindCount())
	}
}

// 5: Opening a comment box in a file shown in the second side falsely reports
// "the comment is open under its line: scroll down to read it" because frame.go
// calls noteOpened() before paintSide(..., paneRight).
func TestZZNeonCommentBoxNoteOpenedSecondSide(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc, "b.go": "line1\nline2\nline3\n"})
	// Open b.go and move it to the second side.
	w.Open(s.h, "b.go", nil)
	s.settle()
	w.Run(s.h, CmdTabToSecond)
	s.frame()
	if w.fileSide() != paneRight {
		t.Fatalf("expected file role on paneRight, got %v", w.fileSide())
	}
	// Add a comment on line 1 of b.go (clearly visible at the top of the pane).
	w.cur.ed.SelectRange(s.h, 0, 5)
	if _, err := w.cfg.Book.Add("b.go", comments.Selection{Rev: uint64(w.cur.doc.Buf.Snapshot().Rev()), Start: 0, End: 5}, "hello", comments.Human); err != nil {
		t.Fatal(err)
	}
	s.frame()
	w.say("") // clear any prior message
	w.Run(s.h, CmdCommentBox)
	s.frame()
	if got := w.Message(); strings.Contains(got, "scroll down to read it") {
		t.Fatalf("falsely claimed comment box is off-screen on second side: %q", got)
	}
}

type invHost struct {
	*testHost
	invalidated bool
}

func (h *invHost) Invalidate() { h.invalidated = true }

// 8: Quick Open's fresh refresh returning (nil, nil) ("last list is new enough")
// clears files.asking without calling h.Invalidate(), leaving "refreshing…" stuck on screen.
func TestZZNeonQuickOpenRefreshingInvalidates(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc, "b.go": "hello\n"})
	gate := make(chan struct{})
	w.SetPaths(func(_ context.Context, fresh bool) ([]string, error) {
		if !fresh {
			return []string{"a.go", "b.go"}, nil
		}
		<-gate
		return nil, nil // last list is new enough
	})
	s.chord('p', 0)
	// Wait for the non-fresh response to arrive so "refreshing…" is painted.
	for i := 0; i < 500 && w.files.paths == nil; i++ {
		s.frame()
	}
	if say, _ := w.openSay(); say != "refreshing…" {
		t.Fatalf("expected refreshing… while fresh call is pending, got %q", say)
	}
	ih := &invHost{testHost: s.h}
	close(gate)
	// Drain posted jobs without painting a new frame; the fresh callback must invalidate.
	for i := 0; i < 500 && w.files.asking; i++ {
		w.runJobs(ih)
		runtime.Gosched() // manager ruling: test's own loop never yields; pre-existing 6/80 at 5142f6e7
	}
	if w.files.asking {
		t.Fatal("fresh call did not complete")
	}
	if !ih.invalidated {
		t.Fatal("fresh refresh returning (nil, nil) cleared asking without calling h.Invalidate(); 'refreshing…' stays stuck")
	}
}
