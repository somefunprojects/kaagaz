package history

import (
	"flag"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/marker"
	"github.com/somefunprojects/kaagaz/text/rope"
)

var (
	ghostSeeds = flag.Int("ghost.seeds", 60, "seeds of the comment-ghost model")
	ghostSteps = flag.Int("ghost.steps", 400, "steps per seed of the comment-ghost model")
)

// The comment-ghost model (b-ghost). Every rune ever written is unique (as
// in the identity oracle), and undo, redo and move put back the same runes,
// so the text names its own characters: where a comment should be is where
// its first and last runes are, found by identity, independent of Map,
// Compose and the history's notes.
//
// After every step, for every comment (a LayerComment marker, Collapse):
//   - if its first and last runes are both in the text, in order, the
//     marker is exactly on them (first rune's start to last rune's end),
//     unless its own runes were once out of order, outside those two, or
//     apart with older text between (torn: an undo of a move, which is
//     never refused, took a line out from between them or put one in);
//   - otherwise it is detached (Deleted, or empty), or its ends sit on its
//     own runes (any its range held at a step before) or on runes written
//     after it was made: an end never jumps onto other text that was there
//     before. (A line moved into a range sits inside it, as R56b reads.)
//
// The person cuts, types over, deletes lines, replaces in several places,
// moves lines up and down, duplicates lines, undoes and redoes; an agent
// inserts, deletes and rewrites (sometimes next to the person's last cut,
// sometimes against a stale revision, sometimes in a turn it then undoes).
// Duplicated runes are no longer unique: comments touching them are left
// unchecked from then on.
func TestGhostModel(t *testing.T) {
	seeds, steps := *ghostSeeds, *ghostSteps
	if testing.Short() {
		seeds, steps = 25, 300
	}
	tot := map[string]int{}
	for seed := range seeds {
		st, err := runGhost(uint64(seed), steps)
		for k, v := range st {
			tot[k] += v
		}
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
	}
	t.Logf("%v", tot)
	// The model must have teeth: comments brought back by undo and carried
	// by moves, checked exactly.
	for _, k := range []string{"exact", "exact-after-undo", "exact-after-move", "detached", "undo", "redo", "move", "move multi", "move refused", "held delete"} {
		if tot[k] == 0 {
			t.Errorf("no %q checks: the model is vacuous", k)
		}
	}
}

type gComment struct {
	id          marker.ID
	first, last rune
	runes       map[rune]bool // its runes when made
	made        rune          // runes above this were written after it was made
	unchecked   bool          // touched by a duplicate
	orig        []rune        // its runes when made, in order
	torn        bool          // its own runes were once out of order (an undo of a move split it)
}

type gWorld struct {
	r        *rand.Rand
	next     rune
	b        *buffer.Buffer
	h        *History
	clk      *clock
	comments []*gComment
	dup      map[rune]bool // runes with a copy somewhere
	serial   map[rune]rune // the order runes were written in
	lastCut  int           // byte offset of the person's last cut, or -1
	turn     buffer.TurnID
	stats    map[string]int
	last     string // the last step, for the failure message
}

func (w *gWorld) fresh(n int, nl bool) string {
	var sb strings.Builder
	for i := range n {
		if nl && i == n-1 {
			sb.WriteByte('\n')
			continue
		}
		w.next++
		// 2-, 3- and 4-byte runes in turn, each one new
		base := [3]rune{0x100, 0x4E00, 0x20000}[w.next%3]
		c := base + w.next/3
		w.serial[c] = w.next
		sb.WriteRune(c)
	}
	return sb.String()
}

var ghostTrace bool

func runGhostTrace(seed uint64, steps int) (map[string]int, error) {
	ghostTrace = true
	defer func() { ghostTrace = false }()
	return runGhost(seed, steps)
}

func runGhost(seed uint64, steps int) (map[string]int, error) {
	w := &gWorld{r: rand.New(rand.NewPCG(seed, 77)), clk: newClock(), dup: map[rune]bool{}, serial: map[rune]rune{}, lastCut: -1, stats: map[string]int{}}
	var lines []string
	for range 6 + w.r.IntN(8) {
		lines = append(lines, w.fresh(1+w.r.IntN(8), false))
	}
	w.b = buffer.New(rope.FromString(strings.Join(lines, "\n")+"\n"), buffer.Options{Now: w.clk.now})
	w.h = New(w.b, Options{})
	defer w.h.Close()
	for i := range steps {
		w.clk.tick(600 * time.Millisecond)
		w.step()
		if ghostTrace {
			if e, ok := w.b.Snapshot().Entry(w.b.Snapshot().Rev()); ok {
				fmt.Printf("   entry %d actor %d %v restores %v\n", e.Rev, e.Actor, e.Changes, e.Restores)
			}
			fmt.Printf("%d %s -> %q\n", i, w.last, w.text())
			for _, c := range w.comments {
				mk, _ := w.b.Snapshot().Marker(c.id)
				fmt.Printf("   c%d %q..%q [%d,%d) del=%v\n", c.id, string(c.first), string(c.last), mk.Start, mk.End, mk.Deleted)
			}
		}
		if err := w.check(); err != nil {
			return w.stats, fmt.Errorf("step %d (%s): %v", i, w.last, err)
		}
	}
	return w.stats, nil
}

func (w *gWorld) text() string { return w.b.Snapshot().Text().String() }

// boundaries returns the byte offsets of the rune starts of s and len(s).
func boundaries(s string) []int {
	var out []int
	for i := range s {
		out = append(out, i)
	}
	return append(out, len(s))
}

func (w *gWorld) randRange(s string, maxLen int) (int, int) {
	bs := boundaries(s)
	i := w.r.IntN(len(bs))
	j := min(len(bs)-1, i+w.r.IntN(maxLen+1))
	return bs[i], bs[j]
}

func (w *gWorld) apply(actor buffer.ActorID, base buffer.Rev, group buffer.GroupHint, edits ...change.Replace) (buffer.Result, error) {
	s, err := w.b.SnapshotAt(base)
	if err != nil {
		return buffer.Result{}, err
	}
	cs, err := change.New(s.Text().Len(), edits...)
	if err != nil {
		return buffer.Result{}, err
	}
	tx := buffer.Tx{Actor: actor, Base: base, Changes: cs, Group: group}
	if actor == agent {
		tx.Turn = w.turn
	}
	return w.b.Apply(tx)
}

func lineSpans(s string) [][2]int { // [start, end incl. terminator)
	var out [][2]int
	st := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			out = append(out, [2]int{st, i + 1})
			st = i + 1
		}
	}
	if st < len(s) {
		out = append(out, [2]int{st, len(s)})
	}
	return out
}

func (w *gWorld) step() {
	s := w.text()
	head := w.b.Snapshot().Rev()
	if s == "" {
		w.last = "insert into the empty text"
		w.apply(human, head, buffer.GroupNew, change.Replace{Text: w.fresh(6, true)})
		return
	}
	grp := buffer.GroupNew
	if w.r.IntN(5) == 0 {
		grp = buffer.GroupJoin
	}
	switch k := w.r.IntN(100); {
	case k < 4 && len(w.comments) > 0: // a held key: delete off one end of a comment, byte by byte, 10 to 60 times
		c := w.comments[w.r.IntN(len(w.comments))]
		mk, _ := w.b.Snapshot().Marker(c.id)
		back := w.r.IntN(2) == 0
		n := 10 + w.r.IntN(51)
		w.last = fmt.Sprintf("hold delete x%d back=%v on comment %d", n, back, c.id)
		w.stats["held delete"]++
		at := mk.Start
		for range n {
			t := w.text()
			if back {
				at = mk.End
				if at == 0 {
					break
				}
				a := at - 1
				for a > 0 && !utf8.RuneStart(t[a]) {
					a--
				}
				w.apply(human, w.b.Snapshot().Rev(), buffer.GroupAuto, change.Replace{Start: a, End: at})
			} else {
				if at >= len(t) {
					break
				}
				z := at + 1
				for z < len(t) && !utf8.RuneStart(t[z]) {
					z++
				}
				w.apply(human, w.b.Snapshot().Rev(), buffer.GroupAuto, change.Replace{Start: at, End: z})
			}
			w.clk.tick(50 * time.Millisecond)
			mk, _ = w.b.Snapshot().Marker(c.id)
		}
	case k < 14: // comment
		w.addComment(s)
	case k < 16 && len(w.comments) > 0:
		i := w.r.IntN(len(w.comments))
		w.b.RemoveMarker(w.comments[i].id)
		w.comments = slices.Delete(w.comments, i, i+1)
		w.last = "remove comment"
	case k < 24: // cut
		a, z := w.randRange(s, 12)
		w.last = fmt.Sprintf("cut [%d,%d)", a, z)
		if _, err := w.apply(human, head, grp, change.Replace{Start: a, End: z}); err == nil && a < z {
			w.lastCut = a
		}
	case k < 31: // type over
		a, z := w.randRange(s, 6)
		w.last = fmt.Sprintf("type over [%d,%d)", a, z)
		w.apply(human, head, grp, change.Replace{Start: a, End: z, Text: w.fresh(1+w.r.IntN(3), w.r.IntN(6) == 0)})
	case k < 35: // insert
		a, _ := w.randRange(s, 0)
		w.last = fmt.Sprintf("insert at %d", a)
		w.apply(human, head, grp, change.Replace{Start: a, End: a, Text: w.fresh(1+w.r.IntN(4), w.r.IntN(4) == 0)})
	case k < 40: // delete line
		ls := lineSpans(s)
		if len(ls) > 1 {
			l := ls[w.r.IntN(len(ls))]
			w.last = fmt.Sprintf("delete line [%d,%d)", l[0], l[1])
			if _, err := w.apply(human, head, buffer.GroupNew, change.Replace{Start: l[0], End: l[1]}); err == nil {
				w.lastCut = l[0]
			}
		}
	case k < 44: // replace in two or three places
		var edits []change.Replace
		at := 0
		for range 2 + w.r.IntN(2) {
			bs := boundaries(s[at:])
			if len(bs) < 3 {
				break
			}
			i := w.r.IntN(min(len(bs)-1, 8))
			j := min(len(bs)-1, i+1+w.r.IntN(3))
			edits = append(edits, change.Replace{Start: at + bs[i], End: at + bs[j], Text: w.fresh(1+w.r.IntN(2), false)})
			at += bs[j]
			if at < len(s) {
				at += len(string([]rune(s[at:])[:1]))
			}
		}
		w.last = fmt.Sprintf("replace %v", edits)
		if len(edits) > 0 {
			w.apply(human, head, buffer.GroupNew, edits...)
		}
	case k < 54: // move a line up or down
		w.move(s, w.r.IntN(2) == 0)
	case k < 57: // duplicate a line below itself
		ls := lineSpans(s)
		l := ls[w.r.IntN(len(ls))]
		if s[l[1]-1] == '\n' {
			text := s[l[0]:l[1]]
			for _, c := range text {
				if c != '\n' {
					w.dup[c] = true
				}
			}
			w.last = fmt.Sprintf("duplicate [%d,%d)", l[0], l[1])
			w.apply(human, head, buffer.GroupNew, change.Replace{Start: l[1], End: l[1], Text: text})
		}
	case k < 70:
		w.last = "undo"
		w.stats["undo"]++
		gUndo(w.h, human)
	case k < 76:
		w.last = "redo"
		w.stats["redo"]++
		gRedo(w.h, human)
	case k < 80: // the agent starts or ends a turn, or undoes its last one
		switch {
		case w.turn == 0:
			w.turn = w.b.BeginTurn(agent)
			w.last = "agent begins turn"
		case w.r.IntN(2) == 0:
			t := w.turn
			w.b.EndTurn(t)
			w.turn = 0
			w.last = "agent undoes its turn"
			gUndoTurn(w.h, t)
		default:
			w.b.EndTurn(w.turn)
			w.turn = 0
			w.last = "agent ends turn"
		}
	default: // the agent edits: near the last cut, anywhere, or against a stale revision
		base := head
		if head > 3 && w.r.IntN(4) == 0 {
			base = head - buffer.Rev(1+w.r.IntN(3))
		}
		bs, _ := w.b.SnapshotAt(base)
		bt := bs.Text().String()
		a, z := w.randRange(bt, 4)
		if w.lastCut >= 0 && base == head && w.r.IntN(2) == 0 {
			bb := boundaries(bt)
			i, _ := slices.BinarySearch(bb, min(w.lastCut, len(bt)))
			i = max(0, min(len(bb)-1, i+w.r.IntN(5)-2))
			a, z = bb[i], bb[min(len(bb)-1, i+w.r.IntN(2))]
		}
		txt := ""
		if a == z || w.r.IntN(2) == 0 {
			txt = w.fresh(1+w.r.IntN(3), false)
		}
		w.last = fmt.Sprintf("agent replaces [%d,%d) at %d with %q", a, z, base, txt)
		w.apply(agent, base, buffer.GroupAuto, change.Replace{Start: a, End: z, Text: txt})
	}
}

// move moves one line (not the last, which has no terminator) up or down
// past its neighbour, as view's moveLines does: the neighbour is taken
// out and put back on the other side, in one change.
func (w *gWorld) move(s string, up bool) {
	ls := lineSpans(s)
	if s[len(s)-1] != '\n' {
		ls = ls[:len(ls)-1]
	}
	if len(ls) < 2 {
		return
	}
	// One to three carets, on lines far enough apart that each block and
	// its neighbour are their own (moveLines joins touching ones).
	var lines []int
	for k := w.r.IntN(len(ls)); k < len(ls) && len(lines) < 1+w.r.IntN(3); k += 2 + w.r.IntN(3) {
		lines = append(lines, k)
	}
	var edits []change.Replace
	type reg struct{ blk, nb [2]int }
	var regs []reg
	for _, i := range lines {
		var nb, blk [2]int
		if up {
			if i == 0 {
				return
			}
			nb, blk = ls[i-1], ls[i]
			edits = append(edits, change.Replace{Start: nb[0], End: nb[1]}, change.Replace{Start: blk[1], End: blk[1], Text: s[nb[0]:nb[1]]})
		} else {
			if i == len(ls)-1 {
				return
			}
			nb, blk = ls[i+1], ls[i]
			edits = append(edits, change.Replace{Start: blk[0], End: blk[0], Text: s[nb[0]:nb[1]]}, change.Replace{Start: nb[0], End: nb[1]})
		}
		regs = append(regs, reg{blk, nb})
	}
	w.last = fmt.Sprintf("move lines %v up=%v", lines, up)
	// The reference refuses a move over a comment it would not carry whole:
	// one that meets a block or its neighbour without lying inside one of them.
	snap := w.b.Snapshot()
	for _, c := range w.comments {
		mk, _ := snap.Marker(c.id)
		if mk.Deleted || mk.Start == mk.End {
			continue
		}
		for _, r := range regs {
			lo, hi := min(r.blk[0], r.nb[0]), max(r.blk[1], r.nb[1])
			in := func(x [2]int) bool { return x[0] <= mk.Start && mk.End <= x[1] }
			if mk.Start < hi && mk.End > lo && !in(r.blk) && !in(r.nb) {
				w.last += " refused"
				w.stats["move refused"]++
				return
			}
		}
	}
	w.stats["move"]++
	if len(lines) > 1 {
		w.stats["move multi"]++
	}
	cs, err := change.New(len(s), edits...)
	if err != nil {
		panic(err)
	}
	w.b.Apply(moveTx(human, w.b.Snapshot().Rev(), cs, edits, s))
}

func (w *gWorld) addComment(s string) {
	bs := boundaries(s)
	for range 10 {
		i := w.r.IntN(len(bs) - 1)
		j := min(len(bs)-1, i+1+w.r.IntN(12))
		a, z := bs[i], bs[j]
		body := []rune(s[a:z])
		if len(body) == 0 || body[0] == '\n' || body[len(body)-1] == '\n' || w.dup[body[0]] || w.dup[body[len(body)-1]] {
			continue
		}
		mk, err := w.b.AddMarker(marker.Spec{Start: a, End: z, Layer: marker.LayerComment, Stick: marker.NeverGrows, OnDelete: marker.Collapse})
		if err != nil {
			return
		}
		c := &gComment{id: mk.ID, first: body[0], last: body[len(body)-1], runes: map[rune]bool{}, made: w.next, orig: body}
		for _, r := range body {
			c.runes[r] = true
		}
		w.comments = append(w.comments, c)
		w.last = fmt.Sprintf("comment [%d,%d)", a, z)
		return
	}
}

func (w *gWorld) check() error {
	snap := w.b.Snapshot()
	s := snap.Text().String()
	pos := map[rune][]int{}
	for i, c := range s {
		if c != '\n' {
			pos[c] = append(pos[c], i)
		}
	}
	ctx := w.last
	for _, c := range w.comments {
		for r := range c.runes {
			if w.dup[r] {
				c.unchecked = true
			}
		}
		if c.unchecked {
			continue
		}
		mk, ok := snap.Marker(c.id)
		if !ok {
			return fmt.Errorf("comment %d: marker gone", c.id)
		}
		detached := mk.Deleted || mk.Start == mk.End
		f, l := pos[c.first], pos[c.last]
		if !c.torn && len(f) == 1 && len(l) == 1 {
			// Its own runes out of their order, or outside its two ends (an
			// undo of a move, which cannot be refused, took a line from
			// between them): from then on it may stay detached.
			for _, r := range c.orig {
				if p := pos[r]; r != '\n' && len(p) == 1 && (p[0] < f[0] || p[0] > l[0]) {
					c.torn = true
				}
			}
			c.torn = c.torn || f[0] > l[0]
			if !c.torn { // or other text that was there before it came between them
				own := map[rune]bool{}
				for _, r := range c.orig {
					own[r] = true
				}
				for _, r := range s[f[0]:l[0]] {
					if r != '\n' && !own[r] && w.serial[r] <= c.made && !w.dup[r] {
						c.torn = true
					}
				}
				// line breaks are no one's: a different count of them between
				// its ends may be a line an undo moved in (or a newline typed)
				if strings.Count(s[f[0]:l[0]], "\n") != strings.Count(string(c.orig), "\n") {
					c.torn = true
				}
			}
			if c.torn {
				w.stats["torn"]++
			}
		}
		if !c.torn && len(f) == 1 && len(l) == 1 && f[0] <= l[0] {
			a, z := f[0], l[0]+len(string(c.last))
			if detached || mk.Start != a || mk.End != z {
				return fmt.Errorf("comment %d on %q: want [%d,%d) %q, got [%d,%d) deleted=%v in %q", c.id, string(c.first)+".."+string(c.last), a, z, s[a:z], mk.Start, mk.End, mk.Deleted, s)
			}
			w.stats["exact"]++
			for _, r := range s[a:z] { // what its range holds while it is placed exactly
				c.runes[r] = true
			}
			switch {
			case strings.HasPrefix(ctx, "undo"), strings.HasPrefix(ctx, "redo"), strings.HasPrefix(ctx, "agent undoes"):
				w.stats["exact-after-undo"]++
			case strings.HasPrefix(ctx, "move") && !strings.HasSuffix(ctx, "refused"):
				w.stats["exact-after-move"]++
			}
			continue
		}
		if detached {
			w.stats["detached"]++
			continue
		}
		if mk.Start > mk.End || mk.End > len(s) {
			return fmt.Errorf("comment %d: range [%d,%d) outside the text", c.id, mk.Start, mk.End)
		}
		// Its ends sit on its own runes (those its range held while it was
		// placed exactly: a line moved into it sits inside, as R56b reads),
		// or on runes written after it was made.
		var ends []rune // a line break is no one's: an end on one is not checked
		if rs := []rune(s[mk.Start:mk.End]); len(rs) > 0 {
			ends = []rune{rs[0], rs[len(rs)-1]}
		}
		for _, r := range ends {
			if r != '\n' && r != '\r' && !c.runes[r] && w.serial[r] <= c.made && !w.dup[r] {
				return fmt.Errorf("comment %d ends on %q, text that was there before it and is not its own: [%d,%d) %q", c.id, string(r), mk.Start, mk.End, s[mk.Start:mk.End])
			}
		}
		for _, r := range s[mk.Start:mk.End] { // an end may move inside what it held
			c.runes[r] = true
		}
		w.stats["partial"]++
	}
	return nil
}
