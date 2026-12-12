package comments

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/history"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// b-ghost at the Book: a comment (a draft, a sent one) whose text was cut
// is Current again after undo, Orphaned again after redo; a file closed and
// reopened, or an undo that cannot put the same bytes back, leaves it
// Orphaned as before.

type ghostClock struct{ t time.Time }

func (c *ghostClock) now() time.Time { c.t = c.t.Add(time.Second); return c.t }

func ghostSetup(t *testing.T, text string) (*Book, *buffer.Buffer, *history.History) {
	t.Helper()
	c := &ghostClock{time.Date(2026, 11, 24, 9, 0, 0, 0, time.UTC)}
	buf := buffer.New(rope.FromString(text), buffer.Options{Now: c.now})
	h := history.New(buf, history.Options{})
	t.Cleanup(h.Close)
	b := must(OpenBook(&MemJournal{}, testOptions()))(t)
	must(b.Attach("a.go", buf))(t)
	return b, buf, h
}

func ghostCut(t *testing.T, buf *buffer.Buffer, s string) {
	t.Helper()
	i := strings.Index(str(buf), s)
	if i < 0 {
		t.Fatalf("%q not in %q", s, str(buf))
	}
	edit(t, buf, i, i+len(s), "")
}

func status(t *testing.T, b *Book, id ID, buf *buffer.Buffer) string {
	t.Helper()
	v, _ := b.Get(id)
	if v.Status == Orphaned {
		return "orphaned"
	}
	return fmt.Sprintf("%s %q", v.Status, str(buf)[v.Start:v.End])
}

func TestGhostBookCutUndoRedo(t *testing.T) {
	src := "package a\n\nfunc f() {\n\tx := 1\n\ty := 2\n}\n"
	b, buf, h := ghostSetup(t, src)
	i := strings.Index(src, "x := 1")
	sent := must(b.Add("a.go", sel(buf, i, i+6), "why x?", Human))(t)
	must(b.Seal(SealOptions{}))(t)
	j := strings.Index(src, "y := 2")
	draft := must(b.Add("a.go", sel(buf, j, j+6), "and y?", Human))(t)
	ghostCut(t, buf, "\tx := 1\n\ty := 2\n")
	for _, id := range []ID{sent.ID, draft.ID} {
		if got := status(t, b, id, buf); got != "orphaned" {
			t.Fatalf("after cut: %s", got)
		}
	}
	for k, step := range []func(buffer.ActorID) (buffer.Result, error){hUndo(h), hRedo(h), hUndo(h)} {
		if _, err := step(1); err != nil {
			t.Fatal(err)
		}
		want := [2]string{`current "x := 1"`, `current "y := 2"`}
		if k == 1 {
			want = [2]string{"orphaned", "orphaned"}
		}
		if got := [2]string{status(t, b, sent.ID, buf), status(t, b, draft.ID, buf)}; got != want {
			t.Fatalf("step %d: %v, want %v", k, got, want)
		}
	}
	if d := b.Draft(); len(d) != 1 || d[0].ID != draft.ID || d[0].Status != Current {
		t.Fatalf("draft: %+v", d)
	}
}

// Closed and reopened: ghosts are not saved, so a comment whose text was
// cut stays orphaned, even though the reopened history cannot undo it.
func TestGhostBookReopenedStaysOrphaned(t *testing.T) {
	src := "one\ntwo\nthree\n"
	b, buf, _ := ghostSetup(t, src)
	c := must(b.Add("a.go", sel(buf, 4, 7), "two?", Human))(t)
	ghostCut(t, buf, "two\n")
	ok(t, b.Checkpoint("a.go", nil))
	ok(t, b.Detach("a.go"))
	buf2 := buffer.New(rope.FromString(str(buf)), buffer.Options{})
	must(b.Attach("a.go", buf2))(t)
	if got := status(t, b, c.ID, buf2); got != "orphaned" {
		t.Fatalf("reopened: %s", got)
	}
}

// The undo puts back other bytes than were cut (an agent rewrote the
// deleted text's neighbour into it is impossible; here the person's own
// group retyped part of it): only text byte for byte the same counts.
func TestGhostBookRetypedIsNotUndo(t *testing.T) {
	src := "aa\nkeep me\nbb\n"
	b, buf, _ := ghostSetup(t, src)
	c := must(b.Add("a.go", sel(buf, 3, 10), "?", Human))(t)
	ghostCut(t, buf, "keep me")
	i := strings.Index(str(buf), "\n\n")
	edit(t, buf, i+1, i+1, "keep me") // typed again: not an undo
	if got := status(t, b, c.ID, buf); got != "orphaned" {
		t.Fatalf("retyped: %s", got)
	}
}

// A comment made after the text was cut, on a place the person sees,
// never jumps onto the old text when the cut is undone.
func TestGhostBookMadeAfterCut(t *testing.T) {
	src := "aa\nold text\nbb\n"
	b, buf, h := ghostSetup(t, src)
	ghostCut(t, buf, "old text\n")
	i := strings.Index(str(buf), "bb")
	c := must(b.Add("a.go", sel(buf, i, i+2), "bb?", Human))(t)
	must(hUndo(h)(1))(t)
	if got := status(t, b, c.ID, buf); got != `moved "bb"` {
		t.Fatalf("after undo: %s", got)
	}
}

// The Book model: unique runes (see text/history's ghost model); after
// every step each comment whose first and last runes are both there, in
// order, is on exactly them, Current/Moved if the text between is its
// quote and Changed otherwise; any other comment is Orphaned, or Changed
// with its ends on its own runes (or newer ones), never Current.
func TestGhostBookModel(t *testing.T) {
	seeds, steps := 30, 250
	if testing.Short() {
		seeds, steps = 12, 200
	}
	tot := map[string]int{}
	for seed := range seeds {
		if err := ghostBookRun(t, uint64(seed), steps, tot); err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
	}
	t.Logf("%v", tot)
	for _, k := range []string{"current", "current-after-undo", "orphaned"} {
		if tot[k] == 0 {
			t.Errorf("no %q checks", k)
		}
	}
}

func ghostBookRun(t *testing.T, seed uint64, steps int, st map[string]int) error {
	r := rand.New(rand.NewPCG(seed, 5))
	var next rune
	serial := map[rune]rune{}
	fresh := func(n int) string {
		var sb strings.Builder
		for range n {
			next++
			c := [3]rune{0x100, 0x4E00, 0x20000}[next%3] + next/3
			serial[c] = next
			sb.WriteRune(c)
		}
		return sb.String()
	}
	var lines []string
	for range 8 {
		lines = append(lines, fresh(2+r.IntN(6)))
	}
	clk := &ghostClock{time.Date(2026, 11, 24, 9, 0, 0, 0, time.UTC)}
	buf := buffer.New(rope.FromString(strings.Join(lines, "\n")+"\n"), buffer.Options{Now: clk.now})
	h := history.New(buf, history.Options{})
	defer h.Close()
	b, err := OpenBook(&MemJournal{}, testOptions())
	if err != nil {
		return err
	}
	if _, err := b.Attach("a.go", buf); err != nil {
		return err
	}
	type cm struct {
		id          ID
		first, last rune
		quote       string
		runes       map[rune]bool
		made        rune
	}
	var cms []cm
	bounds := func(s string) []int {
		var out []int
		for i := range s {
			out = append(out, i)
		}
		return append(out, len(s))
	}
	apply := func(actor buffer.ActorID, edits ...change.Replace) {
		snap := buf.Snapshot()
		cs, err := change.New(snap.Text().Len(), edits...)
		if err == nil {
			buf.Apply(buffer.Tx{Actor: actor, Base: snap.Rev(), Changes: cs, Group: buffer.GroupNew})
		}
	}
	last := ""
	for i := range steps {
		s := str(buf)
		bs := bounds(s)
		a := bs[r.IntN(len(bs))]
		z := bs[min(len(bs)-1, sliceIndex(bs, a)+r.IntN(10))]
		switch k := r.IntN(100); {
		case k < 15:
			z = bs[min(len(bs)-1, sliceIndex(bs, a)+1+r.IntN(8))]
			q := s[a:z]
			if q == "" || strings.HasPrefix(q, "\n") || strings.HasSuffix(q, "\n") {
				break
			}
			v, err := b.Add("a.go", sel(buf, a, z), "?", Human)
			if err != nil {
				return err
			}
			rs := []rune(q)
			c := cm{id: v.ID, first: rs[0], last: rs[len(rs)-1], quote: q, runes: map[rune]bool{}, made: next}
			for _, x := range rs {
				c.runes[x] = true
			}
			cms = append(cms, c)
			last = "comment"
		case k < 35:
			last = "cut"
			apply(1, change.Replace{Start: a, End: z})
		case k < 45:
			last = "type over"
			apply(1, change.Replace{Start: a, End: z, Text: fresh(1 + r.IntN(2))})
		case k < 60:
			last = "undo"
			hUndo(h)(1)
		case k < 68:
			last = "redo"
			hRedo(h)(1)
		case k < 75:
			if len(cms) > 3 && r.IntN(3) == 0 {
				_, err := b.Seal(SealOptions{IncludeOrphaned: true})
				_ = err
				last = "seal"
			}
		default:
			last = "agent"
			txt := ""
			if a == z || r.IntN(2) == 0 {
				txt = fresh(1 + r.IntN(2))
			}
			apply(2, change.Replace{Start: a, End: z, Text: txt})
		}
		s = str(buf)
		pos := map[rune]int{}
		for i, c := range s {
			pos[c] = i
		}
		for _, c := range cms {
			v, _ := b.Get(c.id)
			f, okf := pos[c.first]
			l, okl := pos[c.last]
			if okf && okl && f <= l {
				a, z := f, l+len(string(c.last))
				if v.Status == Orphaned || v.Start != a || v.End != z {
					return fmt.Errorf("step %d (%s): %s %q want [%d,%d) %q, got %s [%d,%d) in %q", i, last, c.id, c.quote, a, z, s[a:z], v.Status, v.Start, v.End, s)
				}
				if s[a:z] == c.quote {
					if v.Status != Current && v.Status != Moved {
						return fmt.Errorf("step %d (%s): %s on its quote but %s", i, last, c.id, v.Status)
					}
					st["current"]++
					if last == "undo" || last == "redo" {
						st["current-after-undo"]++
					}
				} else if v.Status != Changed {
					return fmt.Errorf("step %d (%s): %s on %q (quote %q) but %s", i, last, c.id, s[a:z], c.quote, v.Status)
				}
				for _, x := range s[a:z] { // what its range holds while placed exactly
					c.runes[x] = true
				}
				continue
			}
			if v.Status == Orphaned {
				st["orphaned"]++
				continue
			}
			if v.Status == Current || v.Status == Moved {
				return fmt.Errorf("step %d (%s): %s says %s but its text is not all there: [%d,%d) in %q", i, last, c.id, v.Status, v.Start, v.End, s)
			}
			// Its ends sit on its own runes (any its range held at a step
			// before) or on runes written after it was made: an end never
			// jumps onto other text that was there before.
			if rs := []rune(s[v.Start:v.End]); len(rs) > 0 {
				for _, x := range []rune{rs[0], rs[len(rs)-1]} {
					if x != '\n' && !c.runes[x] && serial[x] <= c.made {
						return fmt.Errorf("step %d (%s): %s ends on text not its own: %q", i, last, c.id, s[v.Start:v.End])
					}
				}
				for _, x := range rs {
					c.runes[x] = true
				}
			}
		}
	}
	return nil
}

func sliceIndex(s []int, v int) int {
	for i, x := range s {
		if x == v {
			return i
		}
	}
	return 0
}
