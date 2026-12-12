package buffer

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/somefunprojects/kaagaz/text/rope"
)

// TestStagedRebaseEqualsOneShot checks the promise of rebaseOnto: carrying
// a transaction to the head in any number of stages gives exactly what one
// rebase against everything since its base gives (same change, same
// conflicts with the same payloads, same coalesced hunks), under both
// policies, on random logs with multi-byte text and line breaks, split at
// random revisions. Many logs edit near the transaction, so both the carry
// and the redo-from-base paths are exercised.
func TestStagedRebaseEqualsOneShot(t *testing.T) {
	carried, redone := 0, 0
	for seed := range 3000 {
		r := rand.New(rand.NewPCG(uint64(seed), 77))
		b := New(rope.FromString(randText(r, 5+r.IntN(30))), Options{})
		e := 2 + r.IntN(12)
		for range e {
			s := b.Snapshot()
			b.Apply(Tx{Actor: ActorID(1 + r.IntN(2)), Base: s.Rev(), Changes: randSet(r, s.Text().String())})
		}
		head := b.Snapshot()
		if head.Rev() == 0 {
			continue // every edit trimmed to nothing
		}
		baseRev := Rev(r.IntN(int(head.Rev())))
		base, _ := b.SnapshotAt(baseRev)
		raw := randSet(r, base.Text().String())
		stated := raw.Edits()
		tx := refine(raw, base.Text())

		one := prepared{base: base, orig: tx, stated: stated, at: base, cs: tx}
		oneRefused := one.oneShot(head)

		// Random stages between the base and the head.
		var cuts []Rev
		for range 1 + r.IntN(4) {
			cuts = append(cuts, baseRev+1+Rev(r.IntN(int(head.Rev()-baseRev))))
		}
		slices.Sort(cuts)
		cuts = slices.Compact(append(cuts, head.Rev()))
		st := prepared{base: base, orig: tx, stated: stated, at: base, cs: tx}
		refused := false
		for _, c := range cuts {
			to, _ := b.SnapshotAt(c)
			if c == head.Rev() {
				to = head
			}
			if c != cuts[0] {
				if _, ok := st.carryable(to); ok {
					carried++
				} else {
					redone++
				}
			}
			if refused = st.rebaseOnto(to); refused {
				break
			}
		}
		where := fmt.Sprintf("seed %d: base %d, head %d, cuts %v, tx %v", seed, baseRev, head.Rev(), cuts, tx)
		if refused {
			// Refused at an intermediate head: that must be what one shot
			// against that head says.
			at := st.at
			ref := prepared{base: base, orig: tx, stated: stated, at: base, cs: tx}
			if !ref.oneShot(at) || fmt.Sprint(ref.conflicts) != fmt.Sprint(st.conflicts) {
				t.Fatalf("%s: refused at %d with %+v; one shot there: %+v", where, at.Rev(), st.conflicts, ref.conflicts)
			}
			continue
		}
		if oneRefused {
			t.Fatalf("%s: one shot refuses (%+v), staged does not (cs %v)", where, one.conflicts, st.cs)
		}
		if st.cs.String() != one.cs.String() || fmt.Sprint(st.conflicts) != fmt.Sprint(one.conflicts) || fmt.Sprint(st.coalesced) != fmt.Sprint(one.coalesced) {
			t.Fatalf("%s:\nstaged   %v %+v %+v\none shot %v %+v %+v", where, st.cs, st.conflicts, st.coalesced, one.cs, one.conflicts, one.coalesced)
		}
	}
	t.Logf("later stages: %d carried, %d redone from the base", carried, redone)
	if carried < 1000 || redone < 1000 {
		t.Fatalf("both paths should be exercised: %d carried, %d redone", carried, redone)
	}
}
