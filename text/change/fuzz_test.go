package change

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/somefunprojects/kaagaz/text/rope"
)

// FuzzLaws checks C1-C3, Map, MapSorted and Overlaps on documents and
// change sets generated from the fuzzer's bytes.
func FuzzLaws(f *testing.F) {
	f.Add([]byte{5, 3, 1, 4, 1, 5, 9, 2, 6, 5, 3, 5, 8, 9, 7, 9})
	f.Add([]byte{12, 0, 6, 6, 6, 1, 2, 3, 4, 5, 6, 7, 0, 0, 3, 3, 3})
	f.Fuzz(func(t *testing.T, data []byte) {
		src := bytesSource(data)
		checkLaws(t, &src)
	})
}

// FuzzNew feeds New arbitrary, often invalid, replacements: it must return
// the right error or a canonical set with the meaning of the input.
func FuzzNew(f *testing.F) {
	f.Add(uint8(5), []byte{0, 1, 1, 1, 1, 1, 3, 5, 0})
	f.Fuzz(func(t *testing.T, n uint8, data []byte) {
		doc := ""
		for i := range int(n % 16) {
			doc += string(rune('A' + i))
		}
		var edits []Replace
		for len(data) >= 3 {
			text := ""
			if data[2]%2 == 1 {
				text = pieces[int(data[2]/2)%len(pieces)]
			}
			e := Replace{int(data[0]%20) - 2, int(data[1]%20) - 2, text}
			edits, data = append(edits, e), data[3:]
		}
		s, err := New(len(doc), edits...)
		var live []Replace
		for _, e := range edits {
			if e.Start < 0 || e.Start > e.End || e.End > len(doc) {
				if !errors.Is(err, ErrRange) {
					t.Fatalf("New(%v): err = %v, want ErrRange", edits, err)
				}
				return
			}
			if !e.isNoop() {
				live = append(live, e)
			}
		}
		for i, e := range live {
			for _, g := range live[i+1:] {
				if conflict(e, g) {
					if !errors.Is(err, ErrOverlap) {
						t.Fatalf("New(%v): err = %v, want ErrOverlap", edits, err)
					}
					return
				}
			}
		}
		if err != nil {
			t.Fatalf("New(%v): %v", edits, err)
		}
		checkCanonical(t, s)
		// The model: apply the live edits back to front in sorted order.
		slices.SortStableFunc(live, func(a, b Replace) int {
			if a.Start != b.Start {
				return a.Start - b.Start
			}
			return a.End - b.End
		})
		want := doc
		for _, e := range slices.Backward(live) {
			want = want[:e.Start] + e.Text + want[e.End:]
		}
		if got := apply(doc, s); got != want {
			t.Fatalf("New(%v) = %v gives %q, want %q", edits, s, got, want)
		}
	})
}

// FuzzUntrusted feeds New and Check arbitrary replacements, inserted text
// included, against an arbitrary document, as an agent's patch might be:
// whatever passes both must apply without panicking and give the model's
// result, and whatever is rejected must be rejected for a stated reason.
func FuzzUntrusted(f *testing.F) {
	f.Add("aé😀b\r\n", []byte{2, 2, 'x', 0xc3, 1, 3, 'y', 'z'})
	f.Fuzz(func(t *testing.T, docText string, data []byte) {
		doc := strings.ToValidUTF8(docText, "?")
		var edits []Replace
		for len(data) >= 3 {
			n := int(data[2] % 4)
			text := string(data[3:min(3+n, len(data))])
			edits = append(edits, Replace{int(data[0]) % (len(doc) + 2), int(data[1]) % (len(doc) + 2), text})
			data = data[min(3+n, len(data)):]
		}
		s, err := New(len(doc), edits...)
		if err != nil {
			if !errors.Is(err, ErrRange) && !errors.Is(err, ErrOverlap) && !errors.Is(err, ErrInvalidText) {
				t.Fatalf("New: unexpected error %v", err)
			}
			return
		}
		r := rope.FromString(doc)
		midRune := false
		for _, e := range s.edits {
			for _, off := range []int{e.Start, e.End} {
				midRune = midRune || off < len(doc) && !utf8.RuneStart(doc[off])
			}
		}
		if err := s.Check(r); err != nil {
			if !midRune {
				t.Fatalf("Check rejected a fitting set %v: %v", s, err)
			}
			return
		}
		if midRune {
			t.Fatalf("Check accepted %v with an offset inside a rune of %q", s, doc)
		}
		if got, _ := s.Apply(r); got.String() != apply(doc, s) {
			t.Fatalf("Apply = %q, want %q", got, apply(doc, s))
		}
	})
}
