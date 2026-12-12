package view

import (
	"flag"
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

// multiJoins also checks join marks when several foreign revisions land
// between two frames. Off by default: the composed set (ChangesSince) turns
// "delete the byte before the join, then the bytes after it" into one
// deletion across the join, so the join is dropped in one frame and kept
// across two (see TestZZRev2R110JoinSurvivesDependsOnFrames).
var multiJoins = flag.Bool("r110multijoins", false, "check joins across multi-revision syncs")

// refMark is the reference model for syncMark: a per-byte "restored" label
// (restored bytes survive foreign edits; foreign bytes are never restored)
// plus join points mapped through foreign edits (a join strictly inside a
// foreign edit's removed range is dropped; an insertion at the join leaves
// the join before the inserted text; an edit ending at the join moves it to
// the end of the edit's text).
type refMark struct {
	lab   []bool
	joins []int
}

func (m *refMark) apply(eds []change.Replace) {
	// eds sorted, disjoint, in the pre-edit text.
	var lab []bool
	prev := 0
	for _, ed := range eds {
		lab = append(lab, m.lab[prev:ed.Start]...)
		lab = append(lab, make([]bool, len(ed.Text))...)
		prev = ed.End
	}
	lab = append(lab, m.lab[prev:]...)
	var js []int
	for _, p := range m.joins {
		q, drop := p, false
		delta := 0
		for _, ed := range eds {
			if ed.Start < p && p < ed.End {
				drop = true
				break
			}
			if ed.End < p || (ed.End == p && ed.Start < p) {
				delta += len(ed.Text) - (ed.End - ed.Start)
				continue
			}
			break
		}
		if !drop {
			js = append(js, q+delta)
		}
	}
	m.lab, m.joins = lab, js
}

func (m *refMark) bytes() []int {
	var out []int
	for i, b := range m.lab {
		if b {
			out = append(out, i)
		}
	}
	return out
}

func markBytes(rs []markRange) (bytes []int, joins []int, sorted bool) {
	sorted = true
	last := -1
	for _, r := range rs {
		if r.from < last {
			sorted = false
		}
		last = r.to
		if r.join {
			joins = append(joins, r.from)
			continue
		}
		for i := r.from; i < r.to; i++ {
			bytes = append(bytes, i)
		}
	}
	return
}

// TestZZRev2R110SyncMarkMatchesModel drives syncMark with random marks and
// random multi-edit foreign changes (one or several revisions between
// frames, edits before, after, at the boundaries of, across and inside the
// marks) and compares the result with refMark. Restored bytes must be exactly
// the surviving restored bytes; joins exactly the surviving joins; ranges
// sorted (paint binary-searches them).
func TestZZRev2R110SyncMarkMatchesModel(t *testing.T) {
	rng := rand.New(rand.NewSource(110))
	for iter := 0; iter < 3000; iter++ {
		n := 10 + rng.Intn(40)
		text := strings.Repeat("abcdefghij", 6)[:n]
		doc, ed, _, frame := onePressView(t, text)

		// random marks: distinct, increasing cut points, gaps of >= 1 byte
		var rs []markRange
		ref := &refMark{lab: make([]bool, n)}
		p := rng.Intn(4)
		for p < n {
			if rng.Intn(3) == 0 {
				rs = append(rs, markRange{from: p, to: p, join: true})
				ref.joins = append(ref.joins, p)
			} else {
				q := min(n, p+1+rng.Intn(6))
				rs = append(rs, markRange{from: p, to: q})
				for i := p; i < q; i++ {
					ref.lab[i] = true
				}
				p = q
			}
			p += 1 + rng.Intn(6)
		}
		if len(rs) == 0 {
			doc.Close()
			continue
		}
		ed.sync()
		ed.slot.set(ed, &undoMark{rev: ed.snap.Rev(), rs: slices.Clone(rs)})

		var log []string
		revs := 1 + rng.Intn(3)
		for range revs {
			snap := doc.Buf.Snapshot()
			l := snap.Text().Len()
			var eds []change.Replace
			at := 0
			for at <= l && len(eds) < 6 {
				s := at + rng.Intn(max(1, (l-at)/2+1))
				if s > l {
					break
				}
				e := s
				if rng.Intn(2) == 0 {
					e = min(l, s+rng.Intn(5))
				}
				ins := ""
				if rng.Intn(2) == 0 || s == e {
					ins = strings.Repeat("Z", 1+rng.Intn(3))
				}
				eds = append(eds, change.Replace{Start: s, End: e, Text: ins})
				at = e + 1
			}
			cs, err := change.New(l, eds...)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := doc.Buf.Apply(buffer.Tx{Actor: Agent, Base: snap.Rev(), Changes: cs}); err != nil {
				t.Fatal(err)
			}
			ref.apply(eds)
			log = append(log, fmt.Sprint(eds))
		}
		frame()

		wantB, wantJ := ref.bytes(), ref.joins
		var gotB, gotJ []int
		sorted := true
		if ed.mark != nil {
			gotB, gotJ, sorted = markBytes(ed.mark.rs)
		}
		joinsOK := slices.Equal(gotJ, wantJ) || (revs > 1 && !*multiJoins)
		if !slices.Equal(gotB, wantB) || !joinsOK || !sorted {
			t.Fatalf("iter %d: marks %v, foreign edits %v\n got bytes %v joins %v sorted %v (rs %v)\nwant bytes %v joins %v",
				iter, rs, log, gotB, gotJ, sorted, ed.mark, wantB, wantJ)
		}
		if len(wantB)+len(gotJ) == 0 && ed.mark != nil {
			t.Fatalf("iter %d: every mark gone but highlight still active: %v", iter, ed.mark.rs)
		}
		doc.Close()
	}
}

// TestZZRev2R110RedoAfterForeignEdit: undo, an agent edits before the
// change, redo: the redo highlight is exactly the redone text, at its new
// place, and nothing else.
func TestZZRev2R110RedoAfterForeignEdit(t *testing.T) {
	doc, ed, sf, frame := onePressView(t, "hello world\nsecond\n")
	hl := ed.Theme.Tints.UndoTarget
	ed.SelectRange(sf, 6, 6)
	sf.Type("BIG ")
	frame()
	sf.Send(cmdZ(false))
	frame()
	if got := doc.Buf.Snapshot().Text().String(); got != "hello world\nsecond\n" {
		t.Fatalf("undo: %q", got)
	}
	rev3Agent(t, doc, 0, 0, "agent ")
	frame()
	sf.Send(cmdZ(true))
	frame()
	if got := doc.Buf.Snapshot().Text().String(); got != "agent hello BIG world\nsecond\n" {
		t.Fatalf("redo after foreign edit: %q", got)
	}
	n, texts := r110HLCells(sf.Grid(), hl)
	if n != 4 || strings.Join(texts, "") != "BIG " {
		t.Fatalf("redo highlighted %d cells %q, want \"BIG \":\n%s", n, texts, sf.Dump())
	}
}

// TestZZRev2R110JoinSurvivesDependsOnFrames: an agent deletes the byte
// before a join and then the byte after it. Painted between the two edits the
// join survives both (neither crosses it); with both edits landing before one
// frame the composed change crosses it and the join is dropped. Whether the
// mark survives should not depend on frame timing.
func TestZZRev2R110JoinSurvivesDependsOnFrames(t *testing.T) {
	run := func(frameBetween bool) bool {
		doc, ed, _, frame := onePressView(t, "abcdefghij\n")
		ed.sync()
		ed.slot.set(ed, &undoMark{rev: ed.snap.Rev(), rs: []markRange{{from: 5, to: 5, join: true}}})
		rev3Agent(t, doc, 4, 5, "") // the byte before the join: join now at 4
		if frameBetween {
			frame()
		}
		rev3Agent(t, doc, 4, 5, "") // the byte after the join
		frame()
		return ed.mark != nil && len(ed.mark.rs) == 1 && ed.mark.rs[0].join
	}
	a, b := run(true), run(false)
	if a != b {
		t.Fatalf("join kept with a frame between the two agent deletes: %v; with both before one frame: %v", a, b)
	}
}
