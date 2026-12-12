package ui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
)

// 1. Folded file: step into folded c.go, esc, then Backspace before the next
// frame (replacing the selected match).
func TestZZRev1FindFoldedEscBackspaceNoFrame(t *testing.T) {
	w, s := foldedFind(t)
	s.press(port.KeyEnter, 0)
	s.press(port.KeyEscape, 0)
	s.press(port.KeyBackspace, 0)
	s.frame()
	if c := mbText(w, "c.go"); c != "three\n four\n" {
		t.Fatalf("c.go after esc+Backspace before frame: %q, want %q", c, "three\n four\n")
	}
}

// 2. Folded file: step into folded c.go, esc, cmd-K before frame (refuses),
// then frame, then cmd-K again.
func TestZZRev1FindFoldedCommentKeyRetryAfterFrame(t *testing.T) {
	w, s := foldedFind(t)
	s.press(port.KeyEnter, 0)
	s.press(port.KeyEscape, 0)
	w.Run(s.h, CmdComment) // before frame: c.go not painted yet
	s.frame()
	w.Run(s.h, CmdComment) // after frame: c.go is painted now
	s.frame()
	if w.comp == nil || compPath(w) != "c.go" {
		t.Fatalf("cmd-K after frame: comp=%v msg=%q", w.comp != nil, w.Message())
	}
}

// 3. File closed mid-find (tab closed while find is open).
func TestZZRev1FindFileClosedMidFind(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": "alpha\n", "b.go": "beta\n"})
	w.Open(s.h, "b.go", nil)
	s.settle()
	s.chord('f', 0)
	s.typ("beta")
	s.frame()
	if got := w.FindCount(); got != "1 of 1" {
		t.Fatalf("count %q", got)
	}
	// Close b.go mid-find.
	w.Run(s.h, CmdTabClose)
	s.frame()
	if w.inp != nil {
		t.Fatalf("find box still open after tab closed: kind=%d", w.inp.kind)
	}
	if got := w.FindCount(); got != "" {
		t.Fatalf("FindCount after tab closed: %q", got)
	}
}

// 4. Keys tab in side two with a file in side one: cmd-F, ctrl-G, cmd-P, then
// click into side one.
func TestZZRev1FindKeysTabSideTwoWithFileSideOne(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": "alpha\nbeta\n"})
	s.size = port.Point{X: 1800, Y: 1000}
	s.frame()
	// Put Keys tab in side two while a.go stays in side one.
	w.setFocus(s.h, paneRight)
	w.Run(s.h, CmdKeysList)
	s.frame()
	if w.Focus() != "keys" {
		t.Fatalf("expected keys focused, got %q", w.Focus())
	}
	if !visible(w.fileRect()) || !visible(w.reviewRect()) {
		t.Fatalf("expected both sides visible: file=%v review=%v", w.fileRect(), w.reviewRect())
	}

	// cmd-F from Keys tab in side two must refuse, not open on a.go in side one.
	s.chord('f', 0)
	s.frame()
	if w.inp != nil && w.inp.kind == inputFind {
		t.Fatalf("cmd-F opened find from Keys tab in side two")
	}
	if w.Message() == "" {
		t.Fatal("cmd-F from Keys tab refused without message")
	}

	// ctrl-G from Keys tab in side two must refuse.
	w.Run(s.h, CmdGoToLine)
	s.frame()
	if w.inp != nil && w.inp.kind == inputGoto {
		t.Fatalf("ctrl-G opened goto from Keys tab in side two")
	}

	// cmd-P from Keys tab in side two opens quick open; esc should not lose Keys tab?
	s.chord('p', 0)
	s.frame()
	if w.inp == nil || w.inp.kind != inputOpen {
		t.Fatalf("cmd-P did not open quick open")
	}
	s.press(port.KeyEscape, 0)
	s.frame()

	// Click into side one (a.go); now cmd-F and ctrl-G work on a.go.
	click := port.Point{X: w.fileRect().Min.X + 40, Y: w.fileRect().Min.Y + 20}
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: click, Clicks: 1})
	s.w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: click})
	s.frame()
	s.chord('f', 0)
	s.frame()
	if w.inp == nil || w.inp.kind != inputFind {
		t.Fatalf("cmd-F after clicking side one did not open find (focus=%q msg=%q)", w.Focus(), w.Message())
	}
}

// 5. Quick open paste of only newlines.
func TestZZRev1FindQuickOpenPasteOnlyNewlines(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc, "b.go": "hello\n"})
	w.SetPaths(func(context.Context, bool) ([]string, error) { return []string{"a.go", "b.go"}, nil })
	s.chord('p', 0)
	for i := 0; i < 200 && w.files.asking; i++ {
		s.frame()
	}
	s.typ("b.go")
	s.frame()
	for _, nl := range []string{"\n", "\r\n", "\r", "\n\n\r\n"} {
		s.w.Event(s.h, port.PasteEvent{Text: nl})
		s.frame()
		if got := w.inp.ed.Text(); strings.ContainsAny(got, "\r\n") {
			t.Fatalf("paste %q left newline in box: %q", nl, got)
		}
	}
}

// 6. Comment box partly visible at the bottom edge of side two, in a wrapped row.
func TestZZRev1FindCommentBoxPartlyVisibleSideTwo(t *testing.T) {
	long := strings.Repeat("word ", 60) + "\n"
	text := strings.Repeat("line\n", 18) + long + "after\n"
	w, s := newFind(t, map[string]string{"a.go": abc, "b.go": text})
	s.size = port.Point{X: 1400, Y: 500}
	s.frame()
	w.Open(s.h, "b.go", nil)
	s.settle()
	w.Run(s.h, CmdTabToSecond)
	s.frame()
	w.cur.ed.Wrap = true
	s.frame()
	// Add a comment on a wrapped line near the bottom of the viewport so the box is partly visible.
	off := w.cur.doc.Buf.Snapshot().Text().LineStart(18)
	w.cur.ed.SelectRange(s.h, off, off+4)
	c, err := w.cfg.Book.Add("b.go", comments.Selection{Rev: uint64(w.cur.doc.Buf.Snapshot().Rev()), Start: off, End: off + 4}, "hello\nworld\nline3\nline4\n", comments.Human)
	if err != nil {
		t.Fatal(err)
	}
	s.frame()
	w.say("")
	w.Run(s.h, CmdCommentBox)
	s.frame()
	r, ok := w.cur.ed.BoxRect("c:" + string(c.ID))
	if ok && r.Min.Y+w.th.Space.BoxHeader <= w.fileRect().Dy() && strings.Contains(w.Message(), "scroll down to read it") {
		t.Fatalf("falsely announced off-screen when BoxRect=%v, file=%v: %q", r, w.fileRect(), w.Message())
	}
}

// 7. Agent deletes the current match between a step and the next step (before frame).
func TestZZRev1FindAgentDeletesMatchBeforeNextStep(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": "foo one\nfoo two\nfoo three\n"})
	s.chord('f', 0)
	s.typ("foo")
	s.press(port.KeyEnter, 0) // 2 of 3 at 8
	agentDelete(t, w.cur.doc.Buf, 8, 11)
	s.press(port.KeyEnter, 0) // step to next ("foo three") before frame
	s.press(port.KeyEscape, 0)
	s.frame()
	r := w.cur.ed.Selections().Main()
	if got := w.cur.ed.Text()[r.From():r.To()]; got != "foo" {
		t.Fatalf("selection after step over deleted match: %q", got)
	}
	if r.From() == 0 {
		t.Fatalf("jumped to 1 of 2 instead of next match 'foo three' (at %d)", r.From())
	}
}

// 8. Quick open refresh error while box is closed.
func TestZZRev1FindQuickOpenRefreshErrorClosed(t *testing.T) {
	w, s := newFind(t, map[string]string{"a.go": abc})
	gate := make(chan struct{})
	w.SetPaths(func(_ context.Context, fresh bool) ([]string, error) {
		if fresh {
			<-gate
			return nil, context.DeadlineExceeded
		}
		return []string{"a.go"}, nil
	})
	s.chord('p', 0)
	for end := time.Now().Add(10 * time.Second); w.files.paths == nil && time.Now().Before(end); time.Sleep(time.Millisecond) {
		s.frame()
	}
	s.press(port.KeyEscape, 0)
	s.frame()
	ih := &invHost{testHost: s.h}
	close(gate)
	for end := time.Now().Add(10 * time.Second); w.files.asking && time.Now().Before(end); time.Sleep(time.Millisecond) {
		w.runJobs(ih)
	}
	if w.files.asking || !ih.invalidated {
		t.Fatalf("asking=%v invalidated=%v", w.files.asking, ih.invalidated)
	}
}
