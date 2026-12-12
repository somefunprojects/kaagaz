package changeset_test

import (
	"strings"
	"testing"
	"time"
)

// When a large untracked folder (big/) is already collapsed to TypeUnexamined
// on list 1 and a new file big/4.txt appears on list 2, relisted puts
// big/4.txt (TypeScanChanged) into w.m.Entries. finish() sets cs.Torn=true and
// warns that paths are shown as "changed during scan", but drops big/4.txt
// because big/ is in covered — leaving a torn ChangeSet with zero "changed
// during scan" rows.
func TestZZRev1RelistCoveredUnexaminedHidesTornRow(t *testing.T) {
	f := relistFix(t)
	f.write("big/1.txt", "1\n")
	f.write("big/2.txt", "2\n")
	f.write("big/3.txt", "3\n")
	f.opts.ExamineFiles = 2
	time.Sleep(20 * time.Millisecond)

	cs, g := relistNewLoad(t, f, func() {
		f.write("f.txt", "agent\n") // late: triggers re-list
		f.write("big/4.txt", "4\n")
	})
	if g.lists < 2 {
		t.Fatalf("git listed %d times: the load did not list again", g.lists)
	}
	if !cs.Torn {
		t.Fatalf("not torn: %q", rows(cs))
	}
	for _, fc := range cs.Files {
		if strings.Contains(details(fc), "changed during scan") {
			return
		}
	}
	t.Errorf("cs.Torn=true with warning %q, but no FileChange has \"changed during scan\": %q", cs.Warnings, rows(cs))
}
