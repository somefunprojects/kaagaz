package interleave

import (
	"fmt"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/yield"
)

// around(at) checks `in.Point == at` without checking `in.N == 0`
// (interleave.go:352). A replayed order naming an unreachable pass of "before"
// (e.g. ev@before#99 when Scenario.Points is empty) is fired before Op, marked
// fired, and reported as PASS instead of failing as unreached.
func TestZZTgrev3ReplayBeforePassNumberFailsWhenUnreached(t *testing.T) {
	t.Setenv("INTERLEAVE_ORDER", "ev@before#99")
	res := Explore(t, Scenario{
		Setup: func(testing.TB) World {
			return World{
				Op:     func() { yield.Point("zz.other") },
				Events: []Event{{Name: "ev", Do: func() {}}},
				Check:  func() error { return nil },
			}
		},
	})
	if len(res.Fails) == 0 {
		t.Fatalf("INTERLEAVE_ORDER=ev@before#99 fired before Op and passed even though before#99 was never reached (%s)", res.Summary())
	}
}

// Because around("before") ignores in.N, a yield point literally named "before"
// has its ev@before#1 order hijacked before Op starts and never fires inside Op.
func TestZZTgrev3PointNamedBeforeFiresInsideOp(t *testing.T) {
	res := Explore(t, Scenario{
		Setup: func(testing.TB) World {
			var inOp, hitInside bool
			return World{
				Op: func() {
					inOp = true
					yield.Point("before")
					inOp = false
				},
				Events: []Event{
					{Name: "ev", Do: func() {
						if inOp {
							hitInside = true
						}
					}},
				},
				Check: func() error {
					if hitInside {
						return fmt.Errorf("ev landed inside Op at point before#1")
					}
					return nil
				},
			}
		},
		Points: []string{"before"},
	})
	if len(res.Fails) == 0 {
		t.Fatalf("ev@before#1 was fired by around(\"before\") instead of at yield.Point(\"before\") inside Op (%s)", res.Summary())
	}
}
