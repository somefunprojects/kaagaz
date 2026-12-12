package marker

import (
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/text/change"
)

// FuzzMarkerMap drives adds, removes and change sets from fuzzer bytes,
// with offsets straight from the input (invalid specs must be refused
// with an error), and checks every step against the model: Mark.Map
// against an independent mapping, and Stamp mapped through the log against
// the model (M1).
func FuzzMarkerMap(f *testing.F) {
	f.Add([]byte{0, 3, 5, 1, 2, 0, 9, 1, 4, 4, 0, 7, 2, 2, 1, 3})
	f.Add([]byte("\x00\x00\x10\x01\x00\x09\x09\x09\x02\x03\x04\x05\x06"))
	f.Fuzz(func(t *testing.T, data []byte) {
		next := func(n int) int {
			if len(data) == 0 || n <= 0 {
				return 0
			}
			v := int(data[0]) % n
			data = data[1:]
			return v
		}
		var s Set
		md := markerModel{n: 1 + next(40), live: map[ID]Mark{}, stamp: map[ID]int{}}
		for steps := 0; len(data) > 0 && steps < 100; steps++ {
			switch op := next(8); {
			case op < 3:
				spec := Spec{Start: next(md.n+2) - 1, End: next(md.n + 1), Layer: Layer(next(3)),
					Stick: Stickiness(next(5)), OnDelete: OnDelete(next(3)), Data: uint64(next(256))}
				ns, mk, err := s.Add(spec, uint64(len(md.log)))
				valid := spec.Start >= 0 && spec.Start <= spec.End && spec.Stick <= GrowsAfter && spec.OnDelete <= Collapse
				if (err == nil) != valid {
					t.Fatalf("Add(%+v): err %v", spec, err)
				}
				if err == nil {
					s = ns
					md.live[mk.ID] = mk
					md.stamp[mk.ID] = len(md.log)
				}
			case op < 4 && len(md.live) > 0:
				ids := mapKeys(md.live)
				id := ids[next(len(ids))]
				var ok bool
				if s, ok = s.Remove(id); !ok {
					t.Fatalf("Remove(%d) found nothing", id)
				}
				delete(md.live, id)
			default:
				var edits []change.Replace
				pos := 0
				for range 1 + next(3) {
					start := pos + next(md.n-pos+1)
					end := min(md.n, start+next(5))
					edits = append(edits, change.Replace{Start: start, End: end, Text: strings.Repeat("y", next(4))})
					pos = end + 1
					if pos > md.n {
						break
					}
				}
				cs, err := change.New(md.n, edits...)
				if err != nil {
					t.Fatal(err)
				}
				for id, mk := range md.live {
					want := naiveMap(mk, cs)
					if got := mk.Map(cs); got != want {
						t.Fatalf("Map(%+v, %v) = %+v; model %+v", mk, cs, got, want)
					}
					md.live[id] = want
				}
				md.log = append(md.log, cs)
				md.n = cs.LenAfter()
			}
			md.check(t, s, "fuzz")
		}
	})
}
