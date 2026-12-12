package changeset_test

import (
	"os"
	"testing"
	"time"
)

func rev3AtomicSave(t *testing.T, path, content string) {
	t.Helper()
	tmp := path + ".atomic.tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
}

// SMALL (added by restat, fromgit.go:528,538,552,704): rowsOf indexes only
// wl.Rows, omitting wl.CaseOnly. On macOS APFS, touching a case-only renamed
// file A.go (bytes unchanged) before list 2 puts A.go into stale; sameRow(nil,
// nil) is false, so A.go goes to moved without being re-read, while line 552
// keeps stale in late — spinning all MaxScans passes and tearing (23e4482f7
// ended clean in 2 lists).
func TestZZRev3RestatCaseOnlyTouchTearsAndSpins(t *testing.T) {
	f := newWalkFix(t)
	caseFolds(t, f)
	f.write("a.go", "package a\n")
	f.write("z.txt", "base\n")
	f.commit()
	f.move("a.go", "A.go")
	f.write("A.go", "package a // 0\n")
	f.write("z.txt", "0\n")
	time.Sleep(20 * time.Millisecond)

	g := &listHookGit{
		after: func(n int) {
			if n == 1 {
				f.write("z.txt", "1\n")
			}
		},
		before: func(n int) {
			if n == 2 {
				now := time.Now()
				if err := os.Chtimes(f.abs("A.go"), now, now); err != nil {
					t.Error(err)
				}
			}
		},
	}
	cs := rev3RestatLoad(t, f, g, 4)
	if cs.Torn {
		t.Fatalf("touching case-only renamed A.go (bytes unchanged) tore and ran %d lists (MaxScans=4): %q", g.lists, rows(cs))
	}
	if g.lists > 3 {
		t.Errorf("lists=%d, want <= 3", g.lists)
	}
}

// SMALL (restat added the all-pass spin; rowOf omitted CaseOnly on 23e4482f7):
// a single settled edit to a case-only renamed file A.go before list 2 is never
// re-read, spins all MaxScans passes, and tears.
func TestZZRev3RestatCaseOnlySettledEditBeforeList2TearsAndSpins(t *testing.T) {
	f := newWalkFix(t)
	caseFolds(t, f)
	f.write("a.go", "package a\n")
	f.write("z.txt", "base\n")
	f.commit()
	f.move("a.go", "A.go")
	f.write("A.go", "package a // 0\n")
	f.write("z.txt", "0\n")
	time.Sleep(20 * time.Millisecond)

	g := &listHookGit{
		after: func(n int) {
			if n == 1 {
				f.write("z.txt", "1\n")
			}
		},
		before: func(n int) {
			if n == 2 {
				f.write("A.go", "package a // 1\n")
			}
		},
	}
	cs := rev3RestatLoad(t, f, g, 4)
	if cs.Torn {
		t.Fatalf("settled edit on case-only renamed A.go tore and ran %d lists (MaxScans=4): %q", g.lists, rows(cs))
	}
	if got := shown(cs, "A.go"); got != "package a // 1\n" {
		t.Errorf("A.go=%q, want package a // 1\\n", got)
	}
}

// SMALL (pre-existing on 23e4482f7, fromgit.go:538,704,771): a single atomic
// save on a case-only renamed file A.go right after list 1 (no other writes)
// tears on pass 2 because rowsOf/rowOf omits wl.CaseOnly, making sameRow(nil,
// nil) false.
func TestZZRev3RestatCaseOnlySingleAtomicSaveAfterList1(t *testing.T) {
	f := newWalkFix(t)
	caseFolds(t, f)
	f.write("a.go", "package a\n")
	f.commit()
	f.move("a.go", "A.go")
	f.write("A.go", "package a // 0\n")
	time.Sleep(20 * time.Millisecond)

	g := &listHookGit{
		after: func(n int) {
			if n == 1 {
				rev3AtomicSave(t, f.abs("A.go"), "package a // 1\n")
			}
		},
	}
	cs := rev3RestatLoad(t, f, g, 3)
	if cs.Torn {
		t.Fatalf("single atomic save on case-only renamed A.go after list 1 tore (lists=%d): %q", g.lists, rows(cs))
	}
	if got := shown(cs, "A.go"); got != "package a // 1\n" {
		t.Errorf("A.go=%q, want package a // 1\\n", got)
	}
}
