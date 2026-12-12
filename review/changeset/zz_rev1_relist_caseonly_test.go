package changeset_test

import (
	"testing"
	"time"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// On a case-insensitive disk (macOS APFS, core.ignorecase=true), a tracked
// file renamed only in case (a.go -> A.go) appears only in WorkList.CaseOnly,
// not in WorkList.Rows. When that rename happens between git's first list and
// its re-list, relisted ignores CaseOnly and the load exits clean without
// showing A.go.
func TestZZRev1RelistCaseOnlyRenameMidLoad(t *testing.T) {
	f := newWalkFix(t)
	caseFolds(t, f)
	f.write("f.txt", "f\n")
	f.write("a.go", "package a\n")
	f.commit()
	f.write("f.txt", "edited\n")
	time.Sleep(20 * time.Millisecond)

	cs, g := relistNewLoad(t, f, func() {
		f.write("f.txt", "agent\n") // late: triggers re-list
		f.move("a.go", "A.go")
	})
	if g.lists < 2 {
		t.Fatalf("git listed %d times: the load did not list again", g.lists)
	}
	if cs.Torn {
		return
	}
	if fc := fileAt(cs, "A.go"); fc == nil || fc.Status != changeset.Renamed || fc.OldPath != "a.go" {
		t.Errorf("not torn, and case-only rename a.go -> A.go (in git's second list CaseOnly) is missing: %q", rows(cs))
	}
}

// Reverse direction: a.go was already renamed to A.go before git's first list
// (in wl.CaseOnly) and renamed back to a.go before the re-list (absent from
// again.CaseOnly). relisted ignores CaseOnly and the load exits clean while
// still reporting a.go -> A.go.
func TestZZRev1RelistCaseOnlyRevertMidLoad(t *testing.T) {
	f := newWalkFix(t)
	caseFolds(t, f)
	f.write("f.txt", "f\n")
	f.write("a.go", "package a\n")
	f.commit()
	f.write("f.txt", "edited\n")
	f.move("a.go", "A.go")
	time.Sleep(20 * time.Millisecond)

	cs, g := relistNewLoad(t, f, func() {
		f.write("f.txt", "agent\n") // late: triggers re-list
		f.move("A.go", "a.go")
	})
	if g.lists < 2 {
		t.Fatalf("git listed %d times: the load did not list again", g.lists)
	}
	if !cs.Torn {
		t.Errorf("not torn after case-only rename A.go -> a.go reverted between lists: %q", rows(cs))
	}
}
