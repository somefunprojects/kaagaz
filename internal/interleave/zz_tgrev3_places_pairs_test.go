package interleave

import (
	"fmt"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/yield"
)

// places(passes, perPoint, from) filters by n[p] <= perPoint || n[p] == total[p]
// using the whole-run pass count n[p] rather than passes in passes[from:].
// When Op alone passes P three times (PerPoint=2), Step 2 runs e1@P#3 (the last
// pass). If e1 triggers a retry adding P#4, p.got.passes has 4 passes of P with
// from=2 (P#3); places then drops P#3 itself (n[P]=3 is neither <=2 nor ==4),
// skipping the same-pass pair (e1@P#3, e2@P#3) and reporting a false pass.
func TestZZTgrev3PairsCoverSamePassAfterRetry(t *testing.T) {
	res := Explore(t, Scenario{
		Setup: func(testing.TB) World {
			var retry, inPass3, e1At3, broken bool
			return World{
				Op: func() {
					yield.Point("zz.p") // #1
					yield.Point("zz.p") // #2
					inPass3 = true
					yield.Point("zz.p") // #3 (last pass in alone)
					inPass3 = false
					if retry {
						yield.Point("zz.p") // #4 (only after e1 fires at #3)
					}
				},
				Events: []Event{
					{Name: "e1", Do: func() {
						if inPass3 {
							retry = true
							e1At3 = true
						}
					}},
					{Name: "e2", Do: func() {
						if inPass3 && e1At3 {
							broken = true
						}
					}},
				},
				Check: func() error {
					if broken {
						return fmt.Errorf("e1 and e2 both landed in pass #3")
					}
					return nil
				},
			}
		},
		Points: []string{"zz.p"},
		Pairs:  true,
	})
	if len(res.Fails) == 0 {
		t.Fatalf("Pairs skipped same-pass order e1@zz.p#3,e2@zz.p#3 after e1 added pass #4 (%s)", res.Summary())
	}
}

// Same whole-run count bug in places() across two points: Op alone passes
// [P, P, Q] (PerPoint=2). When e1 fires at Q#1, Op passes P twice more
// ([P, P, Q, P, P]). places(p.got.passes, 2, from=2) drops P#3 (the first pass
// of P reached after e1) because n[P] already reached 2 before from, so
// (e1@Q#1, e2@P#3) is skipped and Explore reports a false pass.
func TestZZTgrev3PairsCoverFirstPassAfterFirstEvent(t *testing.T) {
	res := Explore(t, Scenario{
		Setup: func(testing.TB) World {
			var armed, inP3, broken bool
			return World{
				Op: func() {
					yield.Point("zz.p") // #1
					yield.Point("zz.p") // #2
					yield.Point("zz.q") // #1
					if armed {
						inP3 = true
						yield.Point("zz.p") // #3 (first P after Q#1)
						inP3 = false
						yield.Point("zz.p") // #4 (last P)
					}
				},
				Events: []Event{
					{Name: "arm", Do: func() { armed = true }},
					{Name: "strike", Do: func() {
						if armed && inP3 {
							broken = true
						}
					}},
				},
				Check: func() error {
					if broken {
						return fmt.Errorf("strike landed at zz.p#3 after arm@zz.q#1")
					}
					return nil
				},
			}
		},
		Points: []string{"zz.p", "zz.q"},
		Pairs:  true,
	})
	if len(res.Fails) == 0 {
		t.Fatalf("Pairs skipped arm@zz.q#1,strike@zz.p#3 because zz.p had >=PerPoint passes before zz.q#1 (%s)", res.Summary())
	}
}

// Step 3 skips p.o[0].Point == "after" (interleave.go:207), so two events
// placed after Op (e1@after, e2@after) are never tried even though (e1@before,
// e2@before) and same-pass pairs are tried.
func TestZZTgrev3PairsCoverAfterAfter(t *testing.T) {
	res := Explore(t, Scenario{
		Setup: func(testing.TB) World {
			var opDone, primed, broken bool
			return World{
				Op: func() {
					yield.Point("zz.a")
					opDone = true
				},
				Events: []Event{
					{Name: "prime", Do: func() {
						if opDone {
							primed = true
						}
					}},
					{Name: "trip", Do: func() {
						if opDone && primed {
							broken = true
						}
					}},
				},
				Check: func() error {
					if broken {
						return fmt.Errorf("prime@after then trip@after broke invariant")
					}
					return nil
				},
			}
		},
		Points: []string{"zz.a"},
		Pairs:  true,
	})
	if len(res.Fails) == 0 {
		t.Fatalf("Pairs skipped prime@after,trip@after (%s)", res.Summary())
	}
}
