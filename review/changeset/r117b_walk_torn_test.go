package changeset_test

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/somefunprojects/kaagaz/review/changeset"
)

// Front's ruling 4: "changed since loaded" (R61) and "changed during scan"
// (Torn) are rebuilt on git's list with the same words. The words are
// review/claim's (ChangedShort) and the "changed during scan" detail; these
// tests pin when each is said. The four cases are the manager's A-D.

// R61: after a load, a look at the tree names a path when an agent created
// a file (A), edited a listed file that is not open (C), or edited a file
// with no row; and names none when nothing moved. KEEP.
func TestR117bWalkChangedSinceLoaded(t *testing.T) {
	for _, tc := range []struct {
		name  string
		after func(f *walkFix)
	}{
		{"nothing", func(*walkFix) {}},
		{"agent creates a file (A)", func(f *walkFix) { f.write("g.txt", "new after the load\n") }},
		{"agent creates a file in a new folder", func(f *walkFix) { f.write("newdir/g.txt", "new\n") }},
		{"listed unopened file edited after its read (C)", func(f *walkFix) { f.write("f.txt", "edited again, longer\n") }},
		{"file with no row edited", func(f *walkFix) { f.write("same.txt", "now differs\n") }},
		{"listed file deleted", func(f *walkFix) { f.remove("f.txt") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newWalkFix(t)
			f.write("f.txt", "f\n")
			f.write("same.txt", "same\n")
			f.commit()
			f.write("f.txt", "edited\n")
			cs := f.load()
			wantRows(t, cs, "modified f.txt")
			if p := f.moved(cs); p != "" {
				t.Fatalf("right after the load the tree is said moved at %q", p)
			}
			tc.after(f)
			p := f.moved(cs)
			if (p == "") != (tc.name == "nothing") {
				t.Errorf("moved at %q after %s", p, tc.name)
			}
		})
	}
}

// Torn (B): a file rewritten during every read of it is a "changed during
// scan" row that cannot be reviewed, and the load is Torn with its warning.
// MaxScans is the review's first-load passes (ui firstScans). KEEP.
func TestR117bWalkRewrittenDuringReadIsChangedDuringScan(t *testing.T) {
	f := newWalkFix(t)
	f.write("f.txt", "f\n")
	f.write("g.txt", "g\n")
	f.commit()
	f.write("f.txt", "edited\n")
	f.write("g.txt", "edited\n")
	full, n := f.abs("f.txt"), 0
	*changeset.R117bAfterOpen = func(p string) {
		if p == full {
			n++
			if err := os.WriteFile(full, []byte(fmt.Sprintf("agent write %d\n", n)), 0o644); err != nil {
				t.Error(err)
			}
		}
	}
	t.Cleanup(func() { *changeset.R117bAfterOpen = nil })
	f.opts.MaxScans = 3
	cs := f.load()
	wantTorn(t, cs, "f.txt")
	if fc := fileAt(cs, "g.txt"); fc == nil || fc.Status != changeset.Modified {
		t.Errorf("the file nobody wrote is not shown: %q", rows(cs))
	}
}

// Torn (D): a listed file deleted between the list and its read, with no
// pass after to see the tree settled, is a "changed during scan" row.
// MaxScans 1: with more passes the walk sees a settled delete and shows
// "deleted" (also honest). KEEP.
func TestR117bWalkDeletedBeforeReadIsChangedDuringScan(t *testing.T) {
	f := newWalkFix(t)
	f.write("f.txt", "f\n")
	f.write("g.txt", "g\n")
	f.commit()
	f.write("f.txt", "edited\n")
	full, once := f.abs("f.txt"), false
	*changeset.R117bBeforeOpen = func(p string) {
		if p == full && !once {
			once = true
			if err := os.Remove(full); err != nil {
				t.Error(err)
			}
		}
	}
	t.Cleanup(func() { *changeset.R117bBeforeOpen = nil })
	f.opts.MaxScans = 1
	cs := f.load()
	if !once {
		t.Fatal("premise: f.txt was never opened")
	}
	wantTorn(t, cs, "f.txt")
}

// wantTorn fails unless cs is Torn, p is its one unreviewable "changed
// during scan" row, and the warning says so.
func wantTorn(t *testing.T, cs *changeset.ChangeSet, p string) {
	t.Helper()
	if !cs.Torn {
		t.Fatalf("not torn: %q", rows(cs))
	}
	fc := fileAt(cs, p)
	if fc == nil || len(fc.Changes) != 1 || fc.Changes[0].Kind != changeset.KindUnreadable || !strings.HasPrefix(fc.Changes[0].Detail, "changed during scan") {
		t.Fatalf("%s: %+v, want one \"changed during scan\" change", p, fc)
	}
	if w := strings.Join(cs.Warnings, "\n"); !strings.Contains(w, "changed during scan") {
		t.Errorf("warnings %q do not say \"changed during scan\"", w)
	}
}
