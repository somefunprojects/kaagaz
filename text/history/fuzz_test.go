package history

import (
	"errors"
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/text/buffer"
	"github.com/somefunprojects/kaagaz/text/change"
)

type fuzzInput struct{ b []byte }

func (f *fuzzInput) next(n int) int {
	if len(f.b) == 0 || n <= 0 {
		return 0
	}
	v := int(f.b[0]) % n
	f.b = f.b[1:]
	return v
}

var fuzzTexts = []string{"", "a", "bc", "é", "😀", "\r\n", "\n"}

// FuzzSelectiveUndo interleaves edits by a human and two agents (some
// stale, some in turns) with undo, redo, selective undo of any group and
// undo of turns, under both policies. After each undo it checks H4 (only
// the group's own bytes are deleted), that an all-or-nothing undo with
// conflicts changes nothing, that a conflict-free selective undo matches
// the model (H2), and that undo followed by redo is the identity (H3).
func FuzzSelectiveUndo(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17})
	f.Add([]byte("\x00\x05\x01\x00\x09\x02\x04\x03\x06\x07\x08\x01\x00\x03"))
	f.Fuzz(func(t *testing.T, data []byte) {
		in := &fuzzInput{data}
		b, h, c := setup("line one\nline twö 😀\n")
		var turns []buffer.TurnID
		open := map[buffer.ActorID]buffer.TurnID{}
		for steps := 0; len(in.b) > 0 && steps < 80; steps++ {
			c.tick(time.Duration(in.next(8)) * 100 * time.Millisecond)
			actor := buffer.ActorID(1 + in.next(3))
			switch op := in.next(10); {
			case op < 5:
				s := b.Snapshot()
				base := s.Rev() - buffer.Rev(in.next(min(int(s.Rev())+1, 6)))
				bs, _ := b.SnapshotAt(base)
				text := bs.Text().String()
				start := bs.Text().ClipOffset(in.next(len(text)+1), 0)
				end := bs.Text().ClipOffset(start+in.next(4), 0)
				cs, err := change.New(len(text), change.Replace{Start: start, End: max(start, end), Text: fuzzTexts[in.next(len(fuzzTexts))]})
				if err != nil {
					t.Fatal(err)
				}
				tx := buffer.Tx{Actor: actor, Base: base, Changes: cs}
				if actor != human && in.next(2) == 0 {
					if open[actor] == 0 {
						open[actor] = b.BeginTurn(actor)
						turns = append(turns, open[actor])
					}
					tx.Turn = open[actor]
				}
				if _, err := b.Apply(tx); err != nil {
					t.Fatal(err)
				}
			case op < 6:
				if tt := open[actor]; tt != 0 {
					b.EndTurn(tt)
					delete(open, actor)
				}
			case op < 9:
				var groups []GroupInfo
				for a := range buffer.ActorID(4) {
					u, _ := h.Groups(a)
					groups = append(groups, u...)
				}
				var res buffer.Result
				var err error
				var g GroupInfo
				before := b.Snapshot()
				switch {
				case op == 6 && len(groups) > 0:
					g = groups[in.next(len(groups))]
					p, perr := previewGroup(h, g.ID)
					if perr != nil {
						t.Fatal(perr)
					}
					res, err = h.UndoGroup(g.ID)
					if err == nil && len(p.Conflicts) == 0 {
						// H2 (for a group's first undo): as if the group had never
						// happened.
						start, _ := before.At(g.Entries[0] - 1)
						if want, clean := modelWithout(start, before, g.Entries); clean && b.Snapshot().Text().String() != want {
							got := b.Snapshot().Text().String()
							t.Fatalf("H2: got %q, want %q", got, want)
						}
					}
				case op == 7 && len(turns) > 0:
					res, err = h.UndoTurn(turns[in.next(len(turns))])
				default:
					res, err = h.Undo(actor)
				}
				if errors.Is(err, ErrNothing) {
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				if len(res.Conflicts) > 0 && b.Snapshot().Rev() != before.Rev() {
					t.Fatal("all-or-nothing undo with conflicts changed the text")
				}
				if res.Applied.IsEmpty() {
					continue
				}
				snap := b.Snapshot()
				u, _ := snap.Entry(res.Rev)
				h.mu.Lock()
				own := u.Note.(*note).g.Entries
				h.mu.Unlock()
				if bad := foreignBytes(snap, own, u); bad != "" {
					t.Fatalf("H4: %s", bad)
				}
				// H3: redo right away restores the text.
				if in.next(2) == 0 {
					if _, err := h.Redo(u.Actor); err != nil {
						t.Fatal(err)
					}
					if got := b.Snapshot().Text().String(); got != before.Text().String() {
						t.Fatalf("H3: undo then redo gave %q, want %q", got, before.Text().String())
					}
				}
			default:
				if _, err := h.Redo(actor); err != nil && !errors.Is(err, ErrNothing) {
					t.Fatal(err)
				}
			}
		}
	})
}
