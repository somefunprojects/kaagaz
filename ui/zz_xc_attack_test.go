package ui

import (
	"testing"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/view"
)

// 1. R84 Aim vs cached expand rect: if an agent deletes 2 lines inside an
// excerpt (above its last line, not touching its last line) between the last
// frame and a click on ▼, Aim maps the click upward to the last line's new y,
// moving it off the cached e.xc.r[1]. The click on ▼ then silently misses
// ExpandAt and does not expand (instead landing on the gutter of an earlier line).
func TestZZXCAimShiftOnAgentDeleteMissesDownControl(t *testing.T) {
	l, s := xcLoop(t, 40, 20)
	w := l.W
	rl, body := w.ReviewList(), reviewBody(w)
	it := xcItemOf(t, rl, body)
	down, ok := xcAt(rl, body, it.id, false)
	if !ok {
		t.Fatal("premise: no ▼")
	}
	beforeA, beforeB := xcShown(t, w, it.id)

	ed := rl.EditorOf(it.id)
	buf := ed.Doc.Buf
	snap := buf.Snapshot()
	delStart := snap.Text().LineStart(it.first + 1)
	delEnd := snap.Text().LineStart(it.first + 3)
	cs, err := change.New(snap.Text().Len(), change.Replace{Start: delStart, End: delEnd, Text: ""})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := buf.Apply(buffer.Tx{Actor: view.Agent, Base: snap.Rev(), Changes: cs}); err != nil {
		t.Fatal(err)
	}

	click(s, down)
	s.frame()
	s.frame()

	_, afterB := xcShown(t, w, it.id)
	if afterB <= beforeB-2 && w.Message() == "" {
		t.Fatalf("click on ▼ after agent deleted 2 lines above it neither expanded nor refused (shown %d-%d, was %d-%d, msg=%q)",
			beforeA, afterB, beforeA, beforeB, w.Message())
	}
}

// 2. Results list adjacent hits: MB.more reports only unshown lines up to the
// neighboring hit (matching the "↑/↓ N more lines" edge rows), yet clicking
// ▲/▼ calls ExpandItem (ActAbove/ActBelow, GrowStep=20) instead of stopping at
// the neighbor (ActEdgeAbove/ActEdgeBelow).
func TestZZXCResultsAdjacentHitsConflictWithEdgeRowsAndKey(t *testing.T) {
	t.Run("overexpands_into_clipped_above_breaks_shrink", func(t *testing.T) {
		base, _ := xcFile(80, 0)
		l, s := chgLoop(t, map[string]string{"demo.go": base}, map[string]string{"demo.go": base}, "demo.go")
		w := l.W
		if err := w.OpenMultibuffer(s.h, []string{"demo.go:1-6", "demo.go:22-24"}); err != nil {
			t.Fatal(err)
		}
		s.settle()
		ml, body := w.MultibufferList(), w.bodyOf(w.listSide())
		var ids []view.ItemID
		for _, pi := range ml.PaintedItems() {
			if !pi.Head && ml.EditorOf(pi.ID) != nil {
				ids = append(ids, pi.ID)
			}
		}
		if len(ids) < 2 {
			t.Fatalf("premise: need 2 painted text items, got %d", len(ids))
		}
		hit2 := ids[1]
		up, ok := xcAt(ml, body, hit2, true)
		if !ok {
			t.Fatal("premise: no ▲ on hit 2")
		}
		click(s, up)
		s.frame()
		s.frame()

		fAfter, _, _ := ml.EditorOf(hit2).Shown()
		vt, _ := ml.TextOrigin(hit2)
		click(s, port.Point{X: body.Min.X + body.Dx()*0.6, Y: body.Min.Y + vt + 5})
		if !w.Run(s.h, CmdExcerptShrink) {
			t.Fatal("premise: CmdExcerptShrink refused")
		}
		s.frame()
		s.frame()
		fShrunk, _, _ := ml.EditorOf(hit2).Shown()
		if fShrunk == fAfter {
			t.Fatalf("after clicking ▲ on hit 2 (gap to hit 1 at BOF < 20), first CmdExcerptShrink left top line frozen at %d (over-expanded past hit 1 into clipped hidden lines)", fAfter+1)
		}
	})

	t.Run("zero_gap_hides_down_while_key_still_merges", func(t *testing.T) {
		base, _ := xcFile(80, 0)
		l, s := chgLoop(t, map[string]string{"demo.go": base}, map[string]string{"demo.go": base}, "demo.go")
		w := l.W
		// Hit 1: lines 10-12; Hit 2: lines 13-15 (0-gap adjacent).
		if err := w.OpenMultibuffer(s.h, []string{"demo.go:10-12", "demo.go:13-15"}); err != nil {
			t.Fatal(err)
		}
		s.settle()
		ml, body := w.MultibufferList(), w.bodyOf(w.listSide())
		var ids []view.ItemID
		for _, pi := range ml.PaintedItems() {
			if !pi.Head && ml.EditorOf(pi.ID) != nil {
				ids = append(ids, pi.ID)
			}
		}
		if len(ids) < 2 {
			t.Fatalf("premise: need 2 painted items, got %d", len(ids))
		}
		_, l1, _ := ml.EditorOf(ids[0]).Shown()
		f2, _, _ := ml.EditorOf(ids[1]).Shown()
		if f2 != l1+1 {
			t.Fatalf("premise: hits not 0-gap adjacent: hit1 ends %d, hit2 starts %d", l1, f2)
		}
		_, hasDown := xcAt(ml, body, ids[0], false)

		vt, _ := ml.TextOrigin(ids[0])
		click(s, port.Point{X: body.Min.X + body.Dx()*0.6, Y: body.Min.Y + vt + 2})
		keyWorked := w.Run(s.h, CmdExcerptBelow)
		s.frame()
		s.frame()
		_, afterL, _ := ml.EditorOf(ids[0]).Shown()

		if !hasDown && keyWorked && afterL > l1 {
			t.Fatalf("at 0-gap between adjacent hits (hit1 ends %d, hit2 starts %d), ▼ is absent even though CmdExcerptBelow still expands hit 1 to line %d (merging hit 2)", l1+1, f2+1, afterL+1)
		}
	})
}
