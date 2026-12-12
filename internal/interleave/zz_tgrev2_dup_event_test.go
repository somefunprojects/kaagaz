package interleave

import (
	"fmt"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/yield"
)

// runner.run indexes World.Events by Name in a map (interleave.go:403-407)
// without checking for duplicates. If two events share a name, the second
// silently overwrites the first; the first event never runs and Explore
// passes falsely.
func TestZZTgrev2DuplicateEventNamesFail(t *testing.T) {
	ft := &fatalT{TB: t}
	var res Result
	func() {
		defer func() { _ = recover() }()
		res = Explore(ft, Scenario{
			Setup: func(testing.TB) World {
				var firstRan bool
				return World{
					Op: func() { yield.Point("zz.dup") },
					Events: []Event{
						{Name: "ev", Do: func() { firstRan = true }},
						{Name: "ev", Do: func() {}},
					},
					Check: func() error {
						if firstRan {
							return fmt.Errorf("first event broke invariant")
						}
						return nil
					},
				}
			},
			Points: []string{"zz.dup"},
		})
	}()
	if ft.msg == "" && len(res.Fails) == 0 {
		t.Fatalf("duplicate event names silently dropped the first event and passed (%s)", res.Summary())
	}
}
