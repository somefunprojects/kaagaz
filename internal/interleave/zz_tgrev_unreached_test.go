package interleave

import (
	"fmt"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/yield"
)

// If the first event in a multi-event order fires, breaks an invariant, and
// causes Op to return before reaching the second event's point, runner.run
// returns errUnreached without calling w.Check() (interleave.go:383-390),
// hiding the failure.
func TestZZTgrevPartialOrderStillChecks(t *testing.T) {
	t.Setenv("INTERLEAVE_ORDER", "break@zz.p1#1,noop@zz.p2#1")
	res := Explore(t, Scenario{
		Setup: func(testing.TB) World {
			var broken bool
			return World{
				Op: func() {
					yield.Point("zz.p1")
					if broken {
						return // broken state skips zz.p2
					}
					yield.Point("zz.p2")
				},
				Events: []Event{
					{Name: "break", Do: func() { broken = true }},
					{Name: "noop", Do: func() {}},
				},
				Check: func() error {
					if broken {
						return fmt.Errorf("invariant broken by first event")
					}
					return nil
				},
			}
		},
		Points: []string{"zz.p1", "zz.p2"},
	})
	if len(res.Fails) == 0 {
		t.Fatalf("first event broke the invariant and skipped zz.p2, but Check was never called (%s)", res.Summary())
	}
}

// Replaying an order whose point name is not in Scenario.Points (e.g. a typo
// or renamed point) skips sc.Points validation and returns 0 failures, so Run
// passes silently (interleave.go:156-171, 248-257).
func TestZZTgrevReplayUnknownPointFails(t *testing.T) {
	t.Setenv("INTERLEAVE_ORDER", "spend@toy.typo#1")
	ft := &fatalT{TB: t}
	var res Result
	func() {
		defer func() { _ = recover() }()
		res = Explore(ft, toy(false, false))
	}()
	if ft.msg == "" && len(res.Fails) == 0 {
		t.Fatalf("INTERLEAVE_ORDER naming a point outside sc.Points passed silently (%s)", res.Summary())
	}
}
