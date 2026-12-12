package ui

import (
	"strconv"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/port"
)

// Reviewer tests, round 2 (walk-removed-lines, a17af1122). Promise: every
// stop of the agent-ordered walk either highlights exactly the lines its
// status names, or puts the caret on the anchor line and the status says
// so; it never claims lines that are not shown. A wait for the diff is
// cancelled by anything that moves the user on.

// wr2Named is the lines the status names after "name:" (a comma list of
// lines and ranges), nil when it names none.
func wr2Named(msg, name string) []int {
	i := strings.Index(msg, name+":")
	if i < 0 {
		return nil
	}
	s := msg[i+len(name)+1:]
	if j := strings.IndexByte(s, ' '); j >= 0 {
		s = s[:j]
	}
	var out []int
	for _, part := range strings.Split(s, ",") {
		a, b, _ := strings.Cut(part, "-")
		from, err := strconv.Atoi(a)
		if err != nil {
			return out
		}
		to := from
		if b != "" {
			if to, err = strconv.Atoi(b); err != nil {
				return out
			}
		}
		for l := from; l <= to; l++ {
			out = append(out, l)
		}
	}
	return out
}

// wr2ShownNew is the set of 1-based buffer lines of path the review's
// excerpts show.
func wr2ShownNew(w *Workspace, path string) map[int]bool {
	out := map[int]bool{}
	snap := w.ReviewComposite()
	for i := range snap.Len() {
		x := snap.Item(i)
		it := snap.ItemOf(x.ID)
		if it == nil || it.NewPath != path || x.Text == nil || x.Text.Doc == nil || x.Text.Window == nil || x.Folded {
			continue
		}
		win, ok := x.Text.Window(x.Text.Doc.Buf.Snapshot())
		if !ok || win.Hide {
			continue
		}
		for l := win.First; l <= win.Last; l++ {
			out[l+1] = true
		}
	}
	return out
}

// (a) A new-side stop over two hunks far apart: the review shows two
// excerpts and none of the unchanged lines between them, yet the status
// names the whole range. Already so on editor c3b20789b (placeMsg names
// p.cite() whole on the new side); the base side was fixed by this branch.
func TestZZWR2NewSideNamesUnshownLines(t *testing.T) {
	now := wrLines(80, nil, nil)
	now = strings.Replace(now, "line 5\n", "changed 5\n", 1)
	now = strings.Replace(now, "line 70\n", "changed 70\n", 1)
	r := wrRig(t, wrLines(80, nil, nil), now)
	if _, err := r.order("f.txt:5-70\n"); err != nil {
		t.Fatal(err)
	}
	msg, line := r.step(CmdCallNext)
	shown := wr2ShownNew(r.w, "f.txt")
	var missing []int
	for _, l := range wr2Named(msg, "f.txt") {
		if !shown[l] {
			missing = append(missing, l)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("status %q @%d names %d new lines the review does not show (first %d, last %d)", msg, line, len(missing), missing[0], missing[len(missing)-1])
	}
}

// (b) A wheel scroll in the review while the stop waits for its diff: the
// person moved on to read elsewhere, so the diff landing must not pull the
// caret and view back to the stop.
func TestZZWR2ScrollCancelsWait(t *testing.T) {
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
	r.w.Event(r.s.h, port.ScrollEvent{Pos: port.Point{X: rr.Min.X + rr.Dx()/2, Y: rr.Min.Y + 40}, Delta: port.Point{Y: 300}})
	r.frames()
	waiting := r.w.rv.code.landAfter != nil
	release()
	r.s.until("diff settled", func() bool { return !r.w.Busy() && r.w.rv.code.landAfter == nil })
	r.frames()
	if waiting || r.w.rv.here != nil {
		t.Fatalf("scrolled away while waiting: wait kept=%v; after the diff landed highlight %+v, status %q", waiting, r.w.rv.here, r.w.Message())
	}
}

// (c) A base stop on a read-only copy item (a hidden character in the
// removed text): the copy shows the removed lines as "-" rows, yet the
// status says "lines not shown" and the caret is on the item's heading,
// neither lit nor on an anchor line.
func TestZZWR2CopyStopSaysNotShownWhileShown(t *testing.T) {
	base := wrLines(40, nil, func(i int) string {
		if i == 5 {
			return "hid​den\n"
		}
		return ""
	})
	r := wrRig(t, base, wrLines(40, func(i int) bool { return i == 5 || i == 6 }, nil))
	if _, err := r.order("base:f.txt:5-7\n"); err != nil {
		t.Fatal(err)
	}
	msg, line := r.step(CmdCallNext)
	dump := strings.Join(r.w.rv.code.list.Dump(), "\n")
	if !strings.Contains(dump, "-line 5") || !strings.Contains(dump, "-line 6") {
		t.Fatalf("premise: the copy shows removed base lines 5-7:\n%s", dump)
	}
	if strings.Contains(msg, "not shown") {
		t.Fatalf("status %q @%d says the lines are not shown, but the copy shows them (unlit):\n%s", msg, line, dump)
	}
}
