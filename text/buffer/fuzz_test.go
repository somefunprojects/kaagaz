package buffer

import (
	"testing"

	"github.com/somefunprojects/kaagaz/text/change"
	"github.com/somefunprojects/kaagaz/text/rope"
)

// fuzzInput reads small numbers from fuzzer bytes; it returns 0 once they
// run out.
type fuzzInput struct{ b []byte }

func (f *fuzzInput) next(n int) int {
	if len(f.b) == 0 || n <= 0 {
		return 0
	}
	v := int(f.b[0]) % n
	f.b = f.b[1:]
	return v
}

func (f *fuzzInput) done() bool { return len(f.b) == 0 }

var fuzzTexts = []string{"", "a", "bc", "é", "😀", "\r\n", "\n", "\r", "xyz"}

// FuzzRebase drives stale transactions against a growing log. Offsets and
// lengths come straight from the fuzzer, so many sets are malformed (out
// of range, inside a rune, wrong length): Apply must refuse those with an
// error and change nothing. Well-formed ones are checked against the
// model: B3 (the result is the reference merge of the log since the base
// and the transaction), B4 (a refused transaction changes nothing) and
// replay of every entry.
func FuzzRebase(f *testing.F) {
	f.Add([]byte{3, 1, 0, 2, 5, 1, 4, 0, 0, 3, 2, 1, 7, 7, 0, 1})
	f.Add([]byte("some longer seed with structure \x00\x01\x02\x03\xff"))
	f.Fuzz(func(t *testing.T, data []byte) {
		in := &fuzzInput{data}
		texts := []string{"héllo\r\nwörld 😀\n"}
		b := New(rope.FromString(texts[0]), Options{})
		for steps := 0; !in.done() && steps < 64; steps++ {
			head := Rev(len(texts) - 1)
			base := Rev(in.next(len(texts) + 1)) // may be one past the head
			lenAt := len(texts[head]) + 1
			if base <= head {
				lenAt = len(texts[base])
			}
			var edits []change.Replace
			for range 1 + in.next(3) {
				start := in.next(lenAt + 2)
				edits = append(edits, change.Replace{Start: start, End: start + in.next(4), Text: fuzzTexts[in.next(len(fuzzTexts))]})
			}
			lenBefore := lenAt + in.next(2) - in.next(2) // sometimes wrong
			cs, err := change.New(lenBefore, edits...)
			if err != nil {
				continue // rejected before reaching the buffer
			}
			before := b.Snapshot()
			res, err := b.Apply(Tx{Actor: ActorID(in.next(3)), Base: base, Changes: cs})
			if err != nil {
				if b.Snapshot() != before || res.Rev != head {
					t.Fatalf("a refused transaction changed the buffer")
				}
				continue
			}
			baseText := texts[base]
			trimmed := refine(cs, rope.FromString(baseText)).Edits()
			var l []change.Replace
			if base < head {
				l = refine(composeSteps(t, before, base), rope.FromString(baseText)).Edits()
			}
			var keep []change.Replace
			n := 0
			wordBad := wordConflictModel(trimmed, cs.Edits(), l, baseText)
			for ti, e := range trimmed {
				dup, bad := false, false
				for _, g := range l {
					dup, bad = dup || e == g && e.End > e.Start, bad || conflicts(e, g)
				}
				switch {
				case dup:
				case bad || wordBad[ti]:
					n++
				default:
					keep = append(keep, e)
				}
			}
			if len(res.Conflicts) != n {
				t.Fatalf("%d conflicts, model %d", len(res.Conflicts), n)
			}
			if n > 0 || len(keep) == 0 {
				if b.Snapshot() != before {
					t.Fatalf("B4: refused transaction changed the buffer")
				}
				continue
			}
			want := merge3(baseText, l, keep)
			if got := b.Snapshot().Text().String(); got != want {
				t.Fatalf("B3: got %q, want %q", got, want)
			}
			for _, c := range res.Conflicts {
				if c.Current != want[c.Start:c.End] {
					t.Fatalf("conflict payload %+v does not match the head", c)
				}
			}
			texts = append(texts, want)
		}
		s := b.Snapshot()
		for e := range s.Entries(0) {
			if applyNaive(texts[e.Rev-1], e.Changes) != texts[e.Rev] || applyNaive(texts[e.Rev], e.Inverse) != texts[e.Rev-1] {
				t.Fatalf("entry %d does not replay", e.Rev)
			}
		}
	})
}
