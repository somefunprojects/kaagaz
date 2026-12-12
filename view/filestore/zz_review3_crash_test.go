//go:build darwin

package filestore

// Review 3: the lead "TestReview2CrashDuringExchangeLeavesHiddenFiles
// failed once in a full -race run". That test kills half of its children
// at one fixed point (the moment the temporary file appears) and the other
// half 0 to 250 ms later, by which time most saves on a quiet machine have
// finished: on a quiet run it samples about five points inside the save,
// on a loaded one other, later points. This one spreads the kills evenly
// over the save as measured on this machine, at this moment, so that what
// a loaded run reaches by accident is reached on purpose. Same child, same
// checks (r2crash), same promise.

import (
	"math/rand"
	"path/filepath"
	"testing"
	"time"
)

// PROMISE (Local.Replace, DECISIONS 18): after a kill at any point the
// name holds entirely the old or entirely the new content, and whatever is
// left behind is found and judged by Leftovers at the next open.
// CLASS: crash durability of the exchange route, sampled evenly in time.
// It passes: see the report for what that rules out.
func TestZZReview3CrashSpreadOverTheWholeSave(t *testing.T) {
	if testing.Short() {
		t.Skip("kills 150 children")
	}
	rng := rand.New(rand.NewSource(3))
	var longest time.Duration
	const calibrate = 4
	o := r2crash(t, false, 150, func(i int, dir, name string, start time.Time) {
		r2waitTemp(dir)
		seen := time.Now()
		if i < calibrate { // let it finish: how long is a save, from the temporary file on?
			for dl := seen.Add(10 * time.Second); time.Now().Before(dl); {
				if m, _ := filepath.Glob(filepath.Join(dir, tempPrefix+"*")); len(m) == 0 {
					break
				}
				time.Sleep(50 * time.Microsecond)
			}
			longest = max(longest, time.Since(seen))
			return
		}
		time.Sleep(time.Duration(rng.Int63n(int64(longest)*12/10 + 1)))
	})
	t.Logf("a save takes up to %v from its temporary file to the removal of the old one", longest)
	t.Logf("150 kills: name holds old %d, new %d, mixture %d; finished first %d; stray files %d %v", o.old, o.new, o.mixed, o.doneBeforeKill, o.strays, o.strayNames)
	t.Logf("next open: %d deleted as redundant, %d offered (then discarded), %d not handled", o.cleaned, o.offered, o.unhandled)
	if o.mixed > 0 {
		t.Errorf("%d kills left neither the old nor the new content", o.mixed)
	}
	if o.unhandled > 0 {
		t.Errorf("%d kills left a temporary file that the next open neither deleted nor offered", o.unhandled)
	}
	if o.strays < 20 {
		t.Errorf("only %d kills landed inside the save: the test shows nothing", o.strays)
	}
}
