package interleave

import (
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/somefunprojects/kaagaz/internal/yield"
)

// Explore runs the operation alone twice for discovery, but discards the
// error returned by the second run (interleave.go:184: `again, _ := r.run(t, nil)`).
// A Check failure on the second discovery run is silently ignored and Explore
// reports 0 failures.
func TestZZTgrev2SecondDiscoveryRunErrorNotIgnored(t *testing.T) {
	var runs atomic.Int32
	ft := &fatalT{TB: t}
	var res Result
	func() {
		defer func() { _ = recover() }()
		res = Explore(ft, Scenario{
			Setup: func(testing.TB) World {
				n := runs.Add(1)
				return World{
					Op:     func() { yield.Point("zz.again") },
					Events: []Event{{Name: "noop", Do: func() {}}},
					Check: func() error {
						if n == 2 {
							return fmt.Errorf("invariant broken on second discovery run")
						}
						return nil
					},
				}
			},
			Points: []string{"zz.again"},
		})
	}()
	if ft.msg == "" && len(res.Fails) == 0 {
		t.Fatalf("second discovery run returned a Check error, but Explore discarded it and passed (%s)", res.Summary())
	}
}

// Same silent discard on interleave.go:184 when Op panics on the second
// discovery run: guard catches the panic and returns an error, Explore drops
// it with `_`, and the panic ends in PASS.
func TestZZTgrev2SecondDiscoveryRunPanicNotIgnored(t *testing.T) {
	var runs atomic.Int32
	ft := &fatalT{TB: t}
	var res Result
	func() {
		defer func() { _ = recover() }()
		res = Explore(ft, Scenario{
			Setup: func(testing.TB) World {
				n := runs.Add(1)
				return World{
					Op: func() {
						yield.Point("zz.again.panic")
						if n == 2 {
							panic("boom on second discovery run")
						}
					},
					Events: []Event{{Name: "noop", Do: func() {}}},
					Check:  func() error { return nil },
				}
			},
			Points: []string{"zz.again.panic"},
		})
	}()
	if ft.msg == "" && len(res.Fails) == 0 {
		t.Fatalf("second discovery run panicked in Op, but Explore discarded it and passed (%s)", res.Summary())
	}
}
