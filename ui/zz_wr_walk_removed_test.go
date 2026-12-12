package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
)

// Reviewer tests (walk-removed-lines, 11d428aac). Promise: every stop of
// the agent-ordered walk either highlights exactly the lines its status
// names, or puts the caret on the anchor line and the status says so; it
// never claims lines that are not shown.

// wrLines is "line 1".."line n", one per line.
func wrLines(n int, drop func(i int) bool, extra func(i int) string) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		if drop == nil || !drop(i) {
			fmt.Fprintf(&b, "line %d\n", i)
		}
		if extra != nil {
			b.WriteString(extra(i))
		}
	}
	return b.String()
}

// wrRig is a review of f.txt from base to now.
func wrRig(t *testing.T, base, now string) *orderRig {
	t.Helper()
	return newCustomOrderRig(t,
		map[string]string{"f.txt": base, "keep.txt": "ok\n"},
		"keep.txt",
		func(root string) {
			if err := os.WriteFile(filepath.Join(root, "f.txt"), []byte(now), 0o644); err != nil {
				t.Fatal(err)
			}
		},
	)
}

// wrHighlighted is every base line (1-based) a removed block of path's
// items highlights, sorted.
func wrHighlighted(w *Workspace, path string) []int {
	var out []int
	snap := w.ReviewComposite()
	if snap == nil {
		return nil
	}
	for i := range snap.Len() {
		x := snap.Item(i)
		it := snap.ItemOf(x.ID)
		if it == nil || (it.OldPath != path && it.NewPath != path) || x.Text == nil || x.Text.Doc == nil || x.Text.Window == nil {
			continue
		}
		win, ok := x.Text.Window(x.Text.Doc.Buf.Snapshot())
		if !ok {
			continue
		}
		for _, b := range win.Blocks {
			if b.Note || b.BaseLine < 0 {
				continue
			}
			for r := b.Highlight[0]; r < b.Highlight[1]; r++ {
				out = append(out, b.BaseLine+1+r)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func wrSpan(from, to int) []int {
	var out []int
	for i := from; i <= to; i++ {
		out = append(out, i)
	}
	return out
}

// wrWant checks one stop against the promise: a plain status naming
// base:path:from-to highlights exactly from..to.
func wrWant(t *testing.T, r *orderRig, path, wantMsg string, from, to int) {
	t.Helper()
	msg, line := r.step(CmdCallNext)
	got := wrHighlighted(r.w, path)
	if msg != wantMsg || !slices.Equal(got, wrSpan(from, to)) {
		t.Fatalf("status %q (want %q), caret @%d, highlighted base lines %v, want %v", msg, wantMsg, line, got, wrSpan(from, to))
	}
}

// Removed runs at the start and end of the file, next to added lines, a cut
// run (over tintRemovedMax) landed in its hidden middle, and a deleted file.
func TestZZWRWalkRemovedEdges(t *testing.T) {
	t.Run("start_of_file", func(t *testing.T) {
		r := wrRig(t, wrLines(40, nil, nil), wrLines(40, func(i int) bool { return i <= 2 }, nil))
		if _, err := r.order("base:f.txt:1-2\n"); err != nil {
			t.Fatal(err)
		}
		wrWant(t, r, "f.txt", "1/1 base:f.txt:1-2", 1, 2)
	})
	t.Run("end_of_file", func(t *testing.T) {
		r := wrRig(t, wrLines(40, nil, nil), wrLines(40, func(i int) bool { return i >= 38 }, nil))
		if _, err := r.order("base:f.txt:38-40\n"); err != nil {
			t.Fatal(err)
		}
		wrWant(t, r, "f.txt", "1/1 base:f.txt:38-40", 38, 40)
	})
	t.Run("next_to_added", func(t *testing.T) {
		r := wrRig(t, wrLines(40, nil, nil), wrLines(40, func(i int) bool { return i >= 10 && i <= 12 },
			func(i int) string {
				if i == 12 {
					return "new a\nnew b\n"
				}
				return ""
			}))
		if _, err := r.order("base:f.txt:10-12\n"); err != nil {
			t.Fatal(err)
		}
		wrWant(t, r, "f.txt", "1/1 base:f.txt:10-12", 10, 12)
	})
	t.Run("cut_run_middle", func(t *testing.T) {
		r := wrRig(t, wrLines(400, nil, nil), wrLines(400, func(i int) bool { return i >= 20 && i <= 260 }, nil))
		if _, err := r.order("base:f.txt:100-105\n"); err != nil {
			t.Fatal(err)
		}
		wrWant(t, r, "f.txt", "1/1 base:f.txt:100-105", 100, 105)
	})
	t.Run("deleted_file", func(t *testing.T) {
		r := newOrderRig(t)
		if _, err := r.order("base:old.txt:2-3\n"); err != nil {
			t.Fatal(err)
		}
		msg, line := r.step(CmdCallNext)
		got := wrHighlighted(r.w, "old.txt")
		if !strings.Contains(msg, "not shown") && !slices.Equal(got, []int{2, 3}) {
			t.Fatalf("deleted file stop: status %q @%d names base:old.txt:2-3 but highlights %v", msg, line, got)
		}
	})
}

// A stop over a removed run and the unchanged base lines next to it: the
// status names base lines 28-32, all shown (28-29 as unchanged lines,
// 30-32 as removed rows); only 30-32 are highlighted. Ruling question:
// either the highlight covers what the status names, or the status says
// only the removed lines are lit.
func TestZZWRWalkRemovedRangeWithUnchangedLines(t *testing.T) {
	r := newOrderRig(t)
	if _, err := r.order("base:notes.txt:28-32\n"); err != nil {
		t.Fatal(err)
	}
	msg, line := r.step(CmdCallNext)
	got := wrHighlighted(r.w, "notes.txt")
	lit := len(got)
	if r.w.rv.here != nil && r.w.rv.here.doc == nil {
		lit += r.w.rv.here.to - r.w.rv.here.from + 1
	}
	if msg == "1/1 base:notes.txt:28-32" && lit != 5 {
		t.Fatalf("status %q @%d names 5 base lines; highlighted removed rows %v and nothing else", msg, line, got)
	}
}

// A key cancels the wait for the diff; the status it left must not keep
// saying "loading…" once nothing is loading.
func TestZZWRWalkRemovedKeyCancelClearsLoading(t *testing.T) {
	r := newGitOrderRig(t)
	if _, err := r.order("base:notes.txt:30-32\n"); err != nil {
		t.Fatal(err)
	}
	started, release := holdBaseRead(t, r, "notes.txt", []byte(orderBase()["notes.txt"]), nil)
	defer release()
	r.w.Run(r.s.h, CmdCallNext)
	<-started
	if !strings.Contains(r.w.Message(), "loading") {
		t.Fatalf("premise: status %q while held", r.w.Message())
	}
	r.w.Event(r.s.h, port.Stroke{Key: port.KeyDown})
	release()
	r.s.until("diff settled", func() bool { return !r.w.Busy() })
	r.frames()
	if strings.Contains(r.w.Message(), "loading") {
		t.Fatalf("wait cancelled by a key and the diff landed, status still %q", r.w.Message())
	}
}

// A click in the review while the stop waits for its diff: the person
// moved on, so the landing must not move the caret when the diff lands.
func TestZZWRWalkRemovedClickCancelsWait(t *testing.T) {
	r := newGitOrderRig(t)
	if _, err := r.order("base:notes.txt:30-32\n"); err != nil {
		t.Fatal(err)
	}
	started, release := holdBaseRead(t, r, "notes.txt", []byte(orderBase()["notes.txt"]), nil)
	defer release()
	r.w.Run(r.s.h, CmdCallNext)
	<-started
	if r.w.rv.code.landAfter == nil {
		t.Fatal("premise: waiting")
	}
	rr := r.w.reviewRect()
	pt := port.Point{X: rr.Min.X + rr.Dx()/2, Y: rr.Min.Y + 40}
	r.s.click(pt, 1)
	r.frames()
	_, before := reviewCaretLine(r)
	release()
	r.s.until("diff settled", func() bool { return !r.w.Busy() && r.w.rv.code.landAfter == nil })
	r.frames()
	_, after := reviewCaretLine(r)
	if after != before || r.w.rv.here != nil {
		t.Fatalf("clicked away while waiting (caret @%d), then the diff landed: caret @%d, highlight %+v, status %q", before, after, r.w.rv.here, r.w.Message())
	}
}

// wrFindCanvas counts the rows painted with the find tint.
type wrFindCanvas struct {
	testCanvas
	find  port.Color
	finds int
}

func (c *wrFindCanvas) Fill(_ port.Rect, col port.Color) {
	if col == c.find {
		c.finds++
	}
}

// wrFinds paints one frame and counts its find-tinted fills.
func wrFinds(r *orderRig) int {
	c := &wrFindCanvas{find: r.w.th.Tints.Find}
	r.w.Frame(r.s.h, port.FrameInfo{Now: time.Now(), Size: r.s.size, Scale: 2}, c, testShaper{W: 8})
	return c.finds
}

// A press ends the walk's highlight (frame.go Event: rv.here = nil): the
// removed rows it lit must not stay painted.
func TestZZWRWalkRemovedPressClearsPaintedRows(t *testing.T) {
	r := newOrderRig(t)
	if _, err := r.order("base:notes.txt:30-32\n"); err != nil {
		t.Fatal(err)
	}
	r.step(CmdCallNext)
	if n := wrFinds(r); n == 0 {
		t.Fatal("premise: the stop paints its removed rows with the find tint")
	}
	fr := r.w.fileRect()
	r.s.click(port.Point{X: fr.Min.X + fr.Dx()/2, Y: fr.Min.Y + 20}, 1)
	r.frames()
	if r.w.rv.here != nil {
		t.Fatalf("premise: a press ends the highlight, here=%+v", r.w.rv.here)
	}
	if n := wrFinds(r); n != 0 {
		t.Fatalf("after a press the highlight is gone (rv.here nil) but %d rows still paint with the find tint", n)
	}
}

// A reload while the stop waits for its diff: the wait must end (not stay
// "loading…") and land at most on the stop the walk is on.
func TestZZWRWalkRemovedReloadWhileWaiting(t *testing.T) {
	r := newGitOrderRig(t)
	if _, err := r.order("base:notes.txt:30-32\n"); err != nil {
		t.Fatal(err)
	}
	_, release := holdBaseRead(t, r, "notes.txt", []byte(orderBase()["notes.txt"]), nil)
	r.w.Run(r.s.h, CmdCallNext)
	r.frames()
	release()
	r.reload()
	r.s.until("settled", func() bool { return !r.w.Busy() && r.w.rv.code.landAfter == nil })
	r.frames()
	if strings.Contains(r.w.Message(), "loading") {
		t.Fatalf("after reload status still %q", r.w.Message())
	}
}
