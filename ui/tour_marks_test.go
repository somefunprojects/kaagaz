package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/port"
	"github.com/somefunprojects/kaagaz/view"
)

// Tours, landing 2 (design 22 §3, R40(b)): a stop whose own lines changed
// since hand-over says so on its sentence row until the text is back.

const (
	row1 = "item: 1 of 3 Here c starts."
	row2 = "item: 2 of 3 And here, further down, c ends."
	row3 = "item: 3 of 3 d takes it."
)

// rowOf is the dump's line that starts with row.
func rowOf(t *testing.T, d, row string) string {
	t.Helper()
	for _, l := range strings.Split(d, "\n") {
		if strings.HasPrefix(l, row) {
			return l
		}
	}
	t.Fatalf("no row %q:\n%s", row, d)
	return ""
}

// marked reports whether the sentence row of the dump starting row has the
// "code changed" mark.
func marked(t *testing.T, d, row string) bool {
	t.Helper()
	return strings.Contains(rowOf(t, d, row), tourCodeChanged)
}

// headMarked is marked of the row as the multibuffer has it, in view or
// not.
func headMarked(t *testing.T, p *mbPane, row string) bool {
	t.Helper()
	snap := p.m.Snapshot()
	for i := range snap.Len() {
		it := snap.Item(i)
		if it.Head == nil || it.Head.Kind != view.HeadItem {
			continue
		}
		var ws []string
		for _, c := range it.Head.Cells {
			ws = append(ws, c.Text)
		}
		if l := "item: " + strings.Join(ws, " "); strings.HasPrefix(l, row) {
			return strings.Contains(l, tourCodeChanged)
		}
	}
	t.Fatalf("no row %q", row)
	return false
}

// waitMarks draws frames until the rows are marked as want (by row).
func (x *controlled) waitMarks(t *testing.T, want map[string]bool, needles ...string) string {
	t.Helper()
	var d string
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); {
		d = x.waitMB(t, needles...)
		ok := true
		for r, m := range want {
			ok = ok && headMarked(t, x.l.W.listResults(), r) == m
		}
		if ok {
			return d
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("marks are not %v:\n%s", want, d)
	return ""
}

func writeTourFile(t *testing.T, p, s string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestTourMarkTypingInAStopAndUndo(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	x.s.size = port.Point{X: 1100, Y: 6000} // every row in view, for the dump
	if _, err := x.show(t, tourOf(t, x, tourText)); err != nil {
		t.Fatal(err)
	}
	none := map[string]bool{row1: false, row2: false, row3: false}
	x.waitMarks(t, none, "c line 2", "c line 7", "d line 4")
	// promise 2: its own lines typed in: its row only
	if err := x.l.W.MultibufferGoTo(x.s.h, "c line 7"); err != nil {
		t.Fatal(err)
	}
	x.s.typ("Q")
	x.waitMarks(t, map[string]bool{row1: false, row2: true, row3: false}, "Qc line 7")
	// undo: the text is the hashed text again, the mark goes
	x.s.chord('z', 0)
	x.waitMarks(t, none, "\tc line 7")
	// typed back by hand to the same text: no mark either
	x.s.typ("Q")
	x.waitMarks(t, map[string]bool{row2: true}, "Qc line 7")
	x.s.key("backspace")
	x.waitMarks(t, none, "\tc line 7")
}

func TestTourMarkAgentWritesOnDisk(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	x.s.size = port.Point{X: 1100, Y: 6000} // every row in view, for the dump
	if _, err := x.show(t, tourOf(t, x, tourText)); err != nil {
		t.Fatal(err)
	}
	none := map[string]bool{row1: false, row2: false, row3: false}
	x.waitMarks(t, none, "6\tc line 6", "d line 4")
	c := filepath.Join(x.root, "pkg", "c.go")
	old, _ := os.ReadFile(c)
	// promise 3: lines above, between and below the stops change: they
	// move with their text, no mark
	s := strings.Replace(string(old), "c line 1\n", "agent 1\nagent 1b\n", 1)
	s = strings.Replace(s, "c line 5\n", "agent 5\n", 1)
	s = strings.Replace(s, "c line 8\n", "agent 8\n", 1)
	writeTourFile(t, c, s)
	x.waitMarks(t, none, "3\tc line 2", "7\tc line 6", "8\tc line 7")
	// promise 2: an agent's edit of a stop's own lines (a reload)
	writeTourFile(t, c, strings.Replace(s, "c line 3\n", "c line three\n", 1))
	x.waitMarks(t, map[string]bool{row1: true, row2: false, row3: false}, "c line three")
	// back to the text written about: the mark goes
	writeTourFile(t, c, s)
	x.waitMarks(t, none, "4\tc line 3")
}

func TestTourMarkStopDeletedKeepsSentenceOverGone(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	x.s.size = port.Point{X: 1100, Y: 6000} // every row in view, for the dump
	if _, err := x.show(t, tourOf(t, x, tourText)); err != nil {
		t.Fatal(err)
	}
	x.waitMB(t, "6\tc line 6", "d line 4")
	c := filepath.Join(x.root, "pkg", "c.go")
	old, _ := os.ReadFile(c)
	// promise 4: stop 2's lines deleted
	writeTourFile(t, c, strings.Replace(string(old), "c line 6\nc line 7\n", "", 1))
	d := x.waitMB(t, "changed · was:")
	i, j := strings.Index(d, row2), strings.Index(d, "changed · was:")
	if i < 0 || j < i || strings.Index(d, row3) < j {
		t.Fatalf("stop 2's sentence is not over its gone row, in its place:\n%s", d)
	}
	if marked(t, d, row2) || marked(t, d, row1) {
		t.Fatalf("a deleted stop is said by its own row, not the mark:\n%s", d)
	}
}

func TestTourMarkReplacedTourHashesAgain(t *testing.T) {
	x := newControlled(t)
	refsFiles(t, x)
	x.s.size = port.Point{X: 1100, Y: 6000} // every row in view, for the dump
	if _, err := x.show(t, tourOf(t, x, tourText)); err != nil {
		t.Fatal(err)
	}
	x.waitMB(t, "c line 7")
	if err := x.l.W.MultibufferGoTo(x.s.h, "c line 7"); err != nil {
		t.Fatal(err)
	}
	x.s.typ("Q")
	x.waitMarks(t, map[string]bool{row2: true}, "Qc line 7")
	// the agent hands over the tour again: written now, about this text
	if _, err := x.show(t, tourOf(t, x, tourText)); err != nil {
		t.Fatal(err)
	}
	x.waitMarks(t, map[string]bool{row1: false, row2: false, row3: false}, "Qc line 7")
}

// The mark is computed before each frame that paints a tour: bounded by
// the limits (12 stops of 60 lines), it costs far under a millisecond.
func TestTourMarkFrameCost(t *testing.T) {
	x := newControlled(t)
	var b strings.Builder
	b.WriteString("# Big\n\n")
	for i := range 12 {
		var f strings.Builder
		for l := 1; l <= 60; l++ {
			fmt.Fprintf(&f, "func f%d_%d() { return strings.Repeat(\"x\", %d) } // a line of an ordinary length\n", i, l, l)
		}
		writeTourFile(t, filepath.Join(x.root, "pkg", fmt.Sprintf("big%d.go", i)), f.String())
		fmt.Fprintf(&b, "stop %d\npkg/big%d.go:1-60\n\n", i, i)
	}
	if _, err := x.show(t, tourOf(t, x, b.String())); err != nil {
		t.Fatal(err)
	}
	p := x.l.W.listResults()
	hashed := func() bool {
		for _, st := range p.stops {
			if !st.has {
				return false
			}
		}
		return true
	}
	for end := time.Now().Add(60 * time.Second); !hashed(); time.Sleep(5 * time.Millisecond) { // every file read: every stop hashed
		if time.Now().After(end) {
			t.Fatalf("not every stop was hashed:\n%s", x.l.W.MultibufferDump())
		}
		x.s.frame()
	}
	// the least of a few runs: what it costs, not what a loaded machine adds
	const n = 50
	per := time.Hour
	for range 5 {
		start := time.Now()
		for range n {
			p.tourMarks()
		}
		per = min(per, time.Since(start)/n)
	}
	t.Logf("tourMarks, 12 stops of 60 lines: %v a frame", per)
	if per > time.Millisecond {
		t.Fatalf("tourMarks costs %v a frame (budget 1ms)", per)
	}
}
