package changeset_test

import (
	"testing"
	"time"
)

// A stray .git planted inside a new folder between git's first list and its
// re-list makes git's second list report the folder in WorkList.Hollow (not in
// Rows). relisted ignores Hollow and strayGits only runs on the first list, so
// the load exits clean and hides stray/.git completely.
func TestZZRev1RelistStrayDotGitMidLoad(t *testing.T) {
	f := relistFix(t)
	time.Sleep(20 * time.Millisecond)

	cs, g := relistNewLoad(t, f, func() {
		f.write("f.txt", "agent\n") // late: triggers re-list
		f.writeMode("stray/.git/hooks/post-checkout", "#!/bin/sh\necho hi\n", 0o755)
	})
	if g.lists < 2 {
		t.Fatalf("git listed %d times: the load did not list again", g.lists)
	}
	if cs.Torn || fileAt(cs, "stray/.git/") != nil || fileAt(cs, "stray/.git") != nil {
		return
	}
	t.Errorf("not torn, and stray/.git/ created mid-load is completely hidden: %q", rows(cs))
}
