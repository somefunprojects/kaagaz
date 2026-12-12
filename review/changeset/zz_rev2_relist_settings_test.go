package changeset_test

import (
	"testing"
	"time"
)

// Round 2 review (Opus 5.5) of the re-list. relisted leaves HooksPath and
// Settings out as "Moved's". An agent setting core.hooksPath between git's
// first list and its re-list: git's later list differs (HooksPath,
// Settings), yet the load is not torn, LocalRulesChanged is false (the
// session records the first list's values), and Moved says nothing, so
// no check of this load ever says the setting changed under it.
func TestZZRev2RelistHooksPathMidLoadSaidSomewhere(t *testing.T) {
	f := relistFix(t)
	time.Sleep(20 * time.Millisecond)
	cs, g := relistNewLoad(t, f, func() {
		f.write("f.txt", "agent\n") // late: the load lists again
		f.git("config", "core.hooksPath", "untracked-hooks")
	})
	if g.lists < 2 {
		t.Fatalf("git listed %d times: the load did not list again", g.lists)
	}
	if cs.Torn || cs.LocalRulesChanged {
		return
	}
	if m := f.moved(cs); m == "" {
		t.Errorf("core.hooksPath set mid-load: not torn, LocalRulesChanged false, Moved %q: %q", m, rows(cs))
	}
}
