package ui

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// P5: A refused secondary PRESS during an active primary drag (split drag,
// list selection drag, or scrollbar drag) is ignored whole: no menu, drag
// stays active, and the primary drag/release finishes cleanly. (Round 3
// withdrew the mid-drag secondary release, which was a two-button order
// outside the narrowed promise.)
func TestZZRevMenuEverywhereSecondaryDuringPrimaryDrag(t *testing.T) {
	t.Run("SplitDrag", func(t *testing.T) {
		s, l, _, _ := meMenuReview(t)
		w := s.w
		div := w.lay.divider
		if div.Dy() <= 0 {
			t.Fatal("premise: no vertical divider")
		}
		start := port.Point{X: (div.Min.X + div.Max.X) / 2, Y: div.Min.Y + div.Dy()/2}
		// Start primary split drag.
		w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: start, Clicks: 1, Button: port.ButtonPrimary})
		if !w.dragSplit {
			t.Fatal("premise: split drag did not start")
		}
		splitBefore := w.split
		// Secondary press on review header during active split drag (P5: ignored whole).
		hdr := w.lay.head[w.whereIs(w.reviewTab())]
		hp := port.Point{X: hdr.Min.X + 20, Y: (hdr.Min.Y + hdr.Max.Y) / 2}
		w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: hp, Clicks: 1, Button: port.ButtonSecondary})
		if !w.dragSplit || w.menuPressHeld || meMenuOf(w) != nil || w.split != splitBefore {
			t.Fatalf("secondary press affected active split drag: dragSplit=%v held=%v menu=%q split=%v/%v", w.dragSplit, w.menuPressHeld, meMenuOf(w), w.split, splitBefore)
		}
		// Continue primary drag across the window.
		w.Event(s.h, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: start.X + 120, Y: start.Y}, Button: port.ButtonPrimary})
		w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: start.X + 120, Y: start.Y}, Button: port.ButtonPrimary})
		_ = l
		if w.dragSplit || w.split == splitBefore {
			t.Fatalf("refused secondary press killed active split drag (dragSplit=%v split stayed %v)", w.dragSplit, w.split)
		}
	})

	t.Run("ListSelectionDragStuck", func(t *testing.T) {
		s, l, body, _ := meMenuReview(t)
		w := s.w
		p, _, _, _ := meCodeAt(t, s, l, body, "Zero()")
		// Start primary selection drag in review code.
		w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: p, Clicks: 1, Button: port.ButtonPrimary})
		w.Event(s.h, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: p.X + 20, Y: p.Y}, Button: port.ButtonPrimary})
		if _, drag := l.Dragging(); !drag {
			t.Fatal("premise: list drag not active")
		}
		// Secondary press on review header during active list drag (P5: ignored whole).
		hdr := w.lay.head[w.whereIs(w.reviewTab())]
		hp := port.Point{X: hdr.Min.X + 20, Y: (hdr.Min.Y + hdr.Max.Y) / 2}
		w.Event(s.h, port.PointerEvent{Kind: port.PointerPress, Pos: hp, Clicks: 1, Button: port.ButtonSecondary})
		if _, drag := l.Dragging(); !drag || w.menuPressHeld || meMenuOf(w) != nil {
			t.Fatalf("secondary press affected active list drag: drag=%v held=%v menu=%q", drag, w.menuPressHeld, meMenuOf(w))
		}
		// Continue and finish the primary drag.
		w.Event(s.h, port.PointerEvent{Kind: port.PointerDrag, Pos: port.Point{X: p.X + 40, Y: p.Y}, Button: port.ButtonPrimary})
		w.Event(s.h, port.PointerEvent{Kind: port.PointerRelease, Pos: port.Point{X: p.X + 40, Y: p.Y}, Button: port.ButtonPrimary})
		s.frame()
		if _, drag := l.Dragging(); drag {
			t.Fatalf("list left in stuck drag state after refused secondary press during primary selection drag")
		}
	})

	t.Run("ScrollbarDragStuck", func(t *testing.T) {
		// Build a file long enough to have a scrollbar thumb.
		var sb strings.Builder
		sb.WriteString("package p\n")
		for range 200 {
			sb.WriteString("func F() {}\n")
		}
		r := newDefRigOf(t, map[string]string{"a.go": sb.String()})
		w := r.w
		fs := w.fileSide()
		ed := w.sides[fs].cur.ed
		fr := w.bodyOf(fs)
		// Press on the file pane's scrollbar thumb (inside InLane, left of divider grip).
		sp := port.Point{X: fr.Max.X - w.th.Space.Unit - 2, Y: fr.Min.Y + 40}
		if w.onDivider(sp) || !ed.InLane(port.Point{X: sp.X - fr.Min.X, Y: sp.Y - fr.Min.Y}) {
			t.Fatalf("premise: sp=%v onDivider=%v inLane=%v", sp, w.onDivider(sp), ed.InLane(port.Point{X: sp.X - fr.Min.X, Y: sp.Y - fr.Min.Y}))
		}
		w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: sp, Clicks: 1, Button: port.ButtonPrimary})
		if _, drag := ed.Dragging(); !drag {
			t.Fatal("premise: scrollbar drag not active")
		}
		// Secondary press on the file header during active scrollbar drag (P5: ignored whole).
		hdr := w.lay.head[fs]
		hp := port.Point{X: hdr.Min.X + 12, Y: (hdr.Min.Y + hdr.Max.Y) / 2}
		w.Event(r.h, port.PointerEvent{Kind: port.PointerPress, Pos: hp, Clicks: 1, Button: port.ButtonSecondary})
		if _, drag := ed.Dragging(); !drag || w.menuPressHeld || meMenuOf(w) != nil {
			t.Fatalf("secondary press affected active scrollbar drag: drag=%v held=%v menu=%q", drag, w.menuPressHeld, meMenuOf(w))
		}
		// Release primary button.
		w.Event(r.h, port.PointerEvent{Kind: port.PointerRelease, Pos: sp, Button: port.ButtonPrimary})
		r.frame()
		if _, drag := ed.Dragging(); drag {
			t.Fatalf("editor scrollbar grip left stuck after refused secondary press during primary scrollbar drag")
		}
	})
}

// BIG (P1): When a secondary press lands on code whose ed.Aim(at) fails (stale
// frame after a buffer edit — R84 refusal, NO menu opens), menuPress has
// already closed any open input box (losing typed text), moved focus, and
// ended the review's aim before checking ed.Aim(at).
func TestZZRevMenuEverywhereStaleAimMutatesBeforeRefusal(t *testing.T) {
	s, l, body, _ := meMenuReview(t)
	w := s.w

	// Pick a point on review code, then focus the file side and open find with
	// typed text, then mutate the pressed line WITHOUT a repaint so ed.Aim(at)
	// fails (R84 refusal -> no menu opens).
	fs := w.fileSide()
	p, _, ed, off := meCodeAt(t, s, l, body, "Zero()")
	w.focusSide(s.h, fs)
	w.Run(s.h, CmdFind)
	s.frame()
	s.typ("keepme")
	s.frame()
	if w.inp == nil || w.inp.ed.Text() != "keepme" || w.kside != fs {
		t.Fatalf("premise: find box=%v kside=%v", w.inp != nil, w.kside)
	}
	// Replace bytes on the pressed line without painting a new frame.
	snap := ed.Doc.Buf.Snapshot()
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: off - 1, End: off + 3, Text: "Changed"})
	if err != nil {
		t.Fatalf("premise: change.New failed: %v", err)
	}
	if _, err := ed.Doc.Buf.Apply(buffer.Tx{Actor: view.Agent, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatalf("premise: apply failed: %v", err)
	}

	meRclick(s, p, 0)
	if meMenuOf(w) != nil {
		t.Fatalf("premise: expected R84 refusal (no menu), got %q", meMenuOf(w))
	}
	if w.inp == nil || w.inp.ed.Text() != "keepme" {
		t.Fatalf("secondary press that opened no menu (R84 Aim refusal) closed input box / lost typed text (inp=%v)", w.inp != nil)
	}
	if w.kside != fs {
		t.Fatalf("secondary press that opened no menu (R84 Aim refusal) moved focus from %v to %v", fs, w.kside)
	}
}

// BIG (P1): On an empty workspace (!w.HasFile()), a secondary press on the
// empty pane opens no menu, yet emptyDismiss (ui/empty.go:230) closes an open
// input box (Quick Open / Search) and loses typed text.
func TestZZRevMenuEverywhereEmptyPaneSecondaryClosesInput(t *testing.T) {
	w, s := emptySurface(t, nil)
	w.Run(s.h, CmdQuickOpen)
	s.frame()
	s.typ("keepme")
	s.frame()
	if w.inp == nil || w.inp.ed.Text() != "keepme" {
		t.Fatalf("premise: quick open missing (inp=%v)", w.inp != nil)
	}
	// Right-click on the empty pane body outside the input/quick-open overlays.
	body := w.bodyOf(paneLeft)
	pt := port.Point{X: body.Min.X + 20, Y: body.Max.Y - 20}
	if in(w.lay.inputBox, pt) || in(w.lay.quick, pt) {
		t.Fatalf("premise: point %v overlaps overlay", pt)
	}
	meRclick(s, pt, 0)
	if meMenuOf(w) != nil {
		t.Fatalf("unexpected menu on empty pane: %q", meMenuOf(w))
	}
	if w.inp == nil || w.inp.ed.Text() != "keepme" {
		t.Fatalf("secondary press on empty pane closed input box and lost typed text (inp=%v)", w.inp != nil)
	}
}

// SMALL (P1): frame.go:466 calls w.clearHere() on every PointerPress before
// menuPress, so a refused secondary press (opens no menu) erases the review
// walk's visible highlight (w.rv.here).
func TestZZRevMenuEverywhereRefusedSecondaryClearsWalkHighlight(t *testing.T) {
	s, _, body, _ := meMenuReview(t)
	w := s.w
	w.rv.here = &stopMark{from: 1, to: 2, keys: w.keys, tab: w.focusedTab()}
	s.frame()
	if w.rv.here == nil {
		t.Fatal("premise: stopMark lapsed before press")
	}

	// Refused secondary press on blank space below the review rows.
	blank := port.Point{X: body.Min.X + body.Dx()/2, Y: body.Max.Y - 3}
	meRclick(s, blank, 0)
	if meMenuOf(w) != nil {
		t.Fatalf("premise: unexpected menu on blank space: %q", meMenuOf(w))
	}
	if w.rv.here == nil {
		t.Fatalf("refused secondary press cleared the review walk's highlight (w.rv.here)")
	}
}
