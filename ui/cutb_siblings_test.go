package ui

import (
	"context"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/comments"
	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

func TestCommentBoxAndEditSeenAsIsAndPressAgain(t *testing.T) {
	w, _, s := gatedWorkspace(t, map[string]string{
		"a.go": "package p\n\nfunc Alpha() {\n\treturn\n}\n",
	})
	s.size = port.Point{X: 800, Y: 400}
	w.Event(s.h, port.FocusEvent{Focused: true})
	s.settle()
	if err := w.Open(s.h, "a.go", nil); err != nil {
		t.Fatal(err)
	}
	s.settle()
	s.frame()

	txt := w.cur.ed.Text()
	off := strings.Index(txt, "func Alpha()")
	if _, err := w.cfg.Book.Add("a.go", comments.Selection{
		Rev:   uint64(w.cur.doc.Buf.Snapshot().Rev()),
		Start: off,
		End:   off + len("func Alpha()"),
		Quote: "func Alpha()",
	}, "check alpha", comments.Human); err != nil {
		t.Fatal(err)
	}
	w.bookChanged()
	w.cur.ed.SelectRange(s.h, off, off)
	s.frame()

	// Agent edits the commented line without a repaint: CmdCommentEdit refuses,
	// stays refused before repaint, then succeeds on "press again" after repaint.
	if _, err := w.cur.ed.AgentReplace(off, off+len("func Alpha()"), "func Beta()"); err != nil {
		t.Fatal(err)
	}
	w.Run(s.h, CmdCommentEdit)
	if w.Composing() {
		t.Fatalf("CmdCommentEdit opened composer on unseen agent-edited line (msg=%q)", w.Message())
	}
	if !strings.Contains(w.Message(), "try again") {
		t.Fatalf("CmdCommentEdit refusal message = %q, want 'try again'", w.Message())
	}
	w.Run(s.h, CmdCommentEdit)
	if w.Composing() {
		t.Fatalf("CmdCommentEdit retry opened composer before repaint")
	}
	s.frame()
	w.Run(s.h, CmdCommentEdit)
	if !w.Composing() {
		t.Fatalf("CmdCommentEdit 'press again' after repaint did not open draft (msg=%q)", w.Message())
	}
}

func TestIMECloseModalDuringFindSlotComposition(t *testing.T) {
	r := newDefRig(t)
	// Dirty a.go so MayClose opens the close modal.
	ti := r.w.TextInput()
	a, b := ti.Selection()
	ti.ReplaceText(a, b, "// dirty\n")
	r.frame()

	r.w.Run(r.h, CmdFind)
	r.frame()
	if r.w.inp == nil {
		t.Fatal("premise: find slot not open")
	}
	ti = r.w.TextInput()
	a, b = ti.Selection()
	ti.ReplaceText(a, b, "ni")
	ti.SetMarkedRange(a, a+2)
	ti.SetSelection(a+2, a+2)
	r.frame()
	if !r.w.inp.ed.Composing() {
		t.Fatal("premise: find slot not composing")
	}

	if r.w.MayClose() {
		t.Fatal("premise: MayClose returned true on dirty file")
	}
	r.frame()
	if !r.w.CloseModalOpen() {
		t.Fatal("premise: close modal not open")
	}
	if r.w.inp.ed.Composing() {
		t.Fatal("opening close modal left find slot stuck in Composing()=true")
	}

	// Platform commits while modal is up: must land nowhere.
	h7Commit(r, a, a+2, "に")
	r.settle()

	// Cancel modal with Escape: find slot stays open and Backspace works.
	r.w.Event(r.h, port.Stroke{Key: port.KeyEscape})
	r.settle()
	if r.w.CloseModalOpen() {
		t.Fatal("premise: Esc did not cancel modal")
	}
	if r.w.inp == nil {
		t.Fatal("premise: find slot closed on modal cancel")
	}
	r.w.Event(r.h, port.Stroke{Key: port.KeyBackspace})
	r.frame()
	if got := r.w.inp.ed.Text(); got != "n" {
		t.Fatalf("after cancelling close modal, Backspace in find slot gave %q, want %q", got, "n")
	}
}

func TestIMECompositionInRenameReplaceInFilesAndWorkspaceSymbol(t *testing.T) {
	t.Run("RenameEnterAndEscapeDuringComposition", func(t *testing.T) {
		r := newDefRig(t)
		called := false
		r.w.SetRename(func(_ context.Context, _ RenameRequest) (RenameResult, error) {
			called = true
			return RenameResult{}, nil
		})
		at := strings.Index(r.text(), "Helper")
		r.w.cur.ed.SelectRange(r.h, at, at)
		r.frame()
		r.w.Run(r.h, CmdRename)
		r.frame()
		if r.w.inp == nil || r.w.inp.kind != inputRename {
			t.Fatalf("premise: rename slot not open (msg=%q)", r.w.Message())
		}
		ti := r.w.TextInput()
		a, b := ti.Selection()
		ti.ReplaceText(a, b, "newName")
		ti.SetMarkedRange(a, a+7)
		ti.SetSelection(a+7, a+7)
		r.frame()
		if !r.w.inp.ed.Composing() {
			t.Fatal("premise: rename slot not composing")
		}
		r.w.Event(r.h, port.Stroke{Key: port.KeyEnter})
		r.frame()
		if called || r.w.inp == nil || !r.w.inp.ed.Composing() {
			t.Fatalf("Enter during composition in Rename fired rename=%v inp=%v composing=%v", called, r.w.inp != nil, r.w.inp != nil && r.w.inp.ed.Composing())
		}
		r.w.Event(r.h, port.Stroke{Key: port.KeyEscape})
		r.frame()
		if r.w.inp == nil || r.w.inp.ed.Composing() {
			t.Fatalf("Escape during composition closed Rename slot or kept composing (inp=%v)", r.w.inp != nil)
		}
	})

	t.Run("ReplaceInFilesTabDuringComposition", func(t *testing.T) {
		r := newDefRig(t)
		r.w.Run(r.h, CmdReplaceInFiles)
		r.frame()
		if r.w.inp == nil || r.w.inp.kind != inputSearch || !r.w.inp.repl {
			t.Fatalf("premise: replace-in-files not open (msg=%q)", r.w.Message())
		}
		if r.w.inp.onRepl {
			r.w.replaceSwap(r.h)
			r.frame()
		}
		ti := r.w.TextInput()
		a, b := ti.Selection()
		ti.ReplaceText(a, b, "ka")
		ti.SetMarkedRange(a, a+2)
		ti.SetSelection(a+2, a+2)
		r.frame()
		if !r.w.inp.ed.Composing() {
			t.Fatal("premise: replace-in-files not composing")
		}
		r.w.Event(r.h, port.Stroke{Key: port.KeyTab})
		r.frame()
		if r.w.inp.onRepl || !r.w.inp.ed.Composing() {
			t.Fatalf("Tab during composition in Replace in files swapped lines (onRepl=%v composing=%v)", r.w.inp.onRepl, r.w.inp.ed.Composing())
		}
		r.w.Event(r.h, port.Stroke{Key: port.KeyTab, Mods: port.ModShift})
		r.frame()
		if r.w.inp.onRepl || !r.w.inp.ed.Composing() {
			t.Fatalf("Shift-Tab during composition in Replace in files swapped lines (onRepl=%v composing=%v)", r.w.inp.onRepl, r.w.inp.ed.Composing())
		}
	})

	t.Run("WorkspaceSymbolArrowsAndCtrlNDuringComposition", func(t *testing.T) {
		r := newDefRig(t)
		r.w.SetSymbols(func(_ context.Context, _ string, _ int) (WorkspaceSymbols, error) {
			return WorkspaceSymbols{
				Symbols: []WorkspaceSymbol{
					{Name: "Alpha", Kind: "func", Path: "a.go", Line: 1},
					{Name: "AlsoAlpha", Kind: "func", Path: "a.go", Line: 3},
					{Name: "AnotherAlpha", Kind: "func", Path: "a.go", Line: 5},
				},
				Total: 3,
			}, nil
		})
		r.w.Run(r.h, CmdSymbolWorkspace)
		r.settle()
		if r.w.inp == nil || r.w.inp.symWS == nil {
			t.Fatal("premise: workspace symbol picker not open")
		}
		ti := r.w.TextInput()
		ti.ReplaceText(0, 0, "a")
		ti.SetMarkedRange(0, 1)
		ti.SetSelection(1, 1)
		r.settle()
		if !r.w.inp.ed.Composing() || len(r.w.inp.symWS.rows) < 2 {
			t.Fatalf("premise: composing=%v rows=%d", r.w.inp.ed.Composing(), len(r.w.inp.symWS.rows))
		}
		selBefore := r.w.inp.symWS.sel
		for _, st := range []port.Stroke{
			{Key: port.KeyDown},
			{Key: port.KeyPageDown},
			{Key: port.KeyRune, Rune: 'N', Mods: port.ModCtrl},
		} {
			r.w.Event(r.h, st)
			r.frame()
			if r.w.inp.symWS.sel != selBefore {
				t.Fatalf("stroke %+v during composition moved workspace symbol selection from %d to %d", st, selBefore, r.w.inp.symWS.sel)
			}
		}
	})

	t.Run("CommentBoxOtherKeysDuringCompositionThenNormalEnter", func(t *testing.T) {
		r := newDefRig(t)
		at := strings.Index(r.text(), "Helper")
		r.w.cur.ed.SelectRange(r.h, at, at+len("Helper"))
		r.frame()
		r.w.Run(r.h, CmdComment)
		r.frame()
		if r.w.comp == nil {
			t.Fatal("premise: comment box not open")
		}
		ti := r.w.TextInput()
		ti.ReplaceText(0, 0, "nihon")
		ti.SetMarkedRange(0, 5)
		ti.SetSelection(5, 5)
		r.frame()
		for _, st := range []port.Stroke{
			{Key: port.KeyTab},
			{Key: port.KeyDown},
			{Key: port.KeyUp},
			{Key: port.KeyF6},
			{Key: port.KeyEnter, Mods: port.ModShift},
		} {
			r.w.Event(r.h, st)
			r.frame()
			if r.w.comp == nil || !r.w.comp.ed.Composing() {
				t.Fatalf("stroke %+v during composition closed box or ended composition", st)
			}
		}
		// Escape ends composition in place, then plain Enter submits normally.
		r.w.Event(r.h, port.Stroke{Key: port.KeyEscape})
		r.frame()
		if r.w.comp == nil || r.w.comp.ed.Composing() {
			t.Fatal("Escape did not end composition in place")
		}
		r.w.Event(r.h, port.Stroke{Key: port.KeyEnter})
		r.frame()
		if r.w.comp != nil {
			t.Fatal("plain Enter after composition ended did not submit comment")
		}
		if n := len(r.w.cfg.Book.List("")); n != 1 {
			t.Fatalf("expected 1 comment after submit, got %d", n)
		}
	})
}

func TestIMERightClickMenuDuringMultiCursorComposition(t *testing.T) {
	r := newDefRig(t)
	at := strings.Index(r.text(), "Helper")
	r.w.cur.ed.SelectRange(r.h, at, at)
	r.frame()
	if _, err := r.w.cur.ed.Exec(r.h, "select.addCursorBelow", view.Args{}); err != nil {
		t.Fatal(err)
	}
	r.frame()
	s, e := h7Compose(r)
	if !r.w.cur.ed.Composing() {
		t.Fatal("premise: multi-cursor composition did not start")
	}
	// Right-click on the second cursor's line (inside its suspended range or on Other).
	p := r.point("Other")
	r.w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1, Button: port.ButtonSecondary})
	r.w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: p, Button: port.ButtonSecondary})
	r.frame()
	if !r.w.dropdown.isMenu() {
		t.Fatal("premise: right-click menu did not open")
	}
	if r.w.cur.ed.Composing() {
		t.Fatal("opening right-click menu left editor stuck in Composing()=true")
	}
	// Late commit while menu is open closes menu and lands nowhere.
	h7Commit(r, s, e, "日本")
	r.settle()
	if strings.Contains(r.text(), "日本") {
		t.Fatalf("late commit while menu open landed in file: %q", r.text()[:min(80, len(r.text()))])
	}
	if r.w.cur.ed.Composing() {
		t.Fatal("after menu closed, editor is still Composing()=true")
	}
	// Backspace works immediately (not swallowed by a stuck composition).
	beforeLen := len(r.text())
	r.w.Event(r.h, port.Stroke{Key: port.KeyBackspace})
	r.frame()
	if len(r.text()) != beforeLen-1 {
		t.Fatalf("Backspace after menu close was swallowed: len %d -> %d", beforeLen, len(r.text()))
	}
}
